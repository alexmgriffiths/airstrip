package deploy

import (
	"context"
	"errors"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

const releaseRetention = 30 * 24 * time.Hour

type retentionStore interface {
	PrunableDeployments(context.Context, time.Time) ([]domain.Deployment, error)
	ArtifactReferenced(context.Context, string, string) (bool, error)
	ExpiredRoutingKeys(context.Context, time.Time) ([]store.ExpiredRoute, error)
	DeleteRoutingKey(context.Context, string) error
}

func (s *Service) RunRetention(ctx context.Context) {
	if s.aws == nil {
		return
	}
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		if err := s.ReconcileResources(ctx); err != nil {
			s.log.Warn("resource reconciliation", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) ReconcileResources(ctx context.Context) error {
	claimErr := s.reconcileClaims(ctx)
	st, ok := s.store.(retentionStore)
	if !ok {
		return claimErr
	}
	if cleanup, ok := s.aws.Build.(interface {
		CleanupExpiredRoles(context.Context, string, time.Time) error
	}); ok {
		if err := cleanup.CleanupExpiredRoles(ctx, s.cfg.PlatformName, time.Now().Add(-3*time.Hour)); err != nil {
			return err
		}
	}
	deps, err := st.PrunableDeployments(ctx, time.Now().Add(-releaseRetention))
	if err != nil {
		return err
	}
	var failures []error
	if claimErr != nil {
		failures = append(failures, claimErr)
	}
	apps, listErr := s.store.ListApps(ctx, "")
	if listErr != nil {
		return listErr
	}
	for _, a := range apps {
		if a.Runtime.OrDefault() == domain.RuntimeServerless {
			if cleaner, ok := s.aws.Functions.(interface {
				CleanupVersions(context.Context, string, time.Time) error
			}); ok {
				for _, kind := range s.functionKinds(a) {
					if err := cleaner.CleanupVersions(ctx, s.functionName(a, kind), time.Now().Add(-releaseRetention)); err != nil {
						failures = append(failures, err)
					}
				}
			}
		}
		if a.ResourceGeneration == "" && a.Runtime.OrDefault() == domain.RuntimeStatic && a.Status == domain.AppStatusActive {
			s.retireStack(ctx, a)
		}
	}
	for _, d := range deps {
		err := s.withAppLock(ctx, d.AppID, func(ctx context.Context) error {
			app, err := s.store.GetAppByID(ctx, d.AppID)
			if err != nil {
				return err
			}
			if d.RolloutApp != nil {
				app = *d.RolloutApp
			}
			if d.Runtime == domain.RuntimeServerless || len(d.Release) > 0 {
				state, err := s.aws.Stacks.Status(ctx, s.backgroundStack(app, d))
				if err != nil {
					return err
				}
				if state.State != awsx.StackMissing {
					if state.State != awsx.StackInProgress {
						if err := s.aws.Stacks.Delete(ctx, s.backgroundStack(app, d)); err != nil {
							return err
						}
					}
					return nil
				}
				if s.aws.Sites != nil {
					if err := s.aws.Sites.DeletePrefix(ctx, s.cfg.CDNSitesBucket, app.Slug+"/cache/releases/r"+d.ID+"/"); err != nil {
						return err
					}
				}
			}
			if cleaner, ok := s.aws.Functions.(interface {
				DeleteRelease(context.Context, string, string) error
				CleanupVersions(context.Context, string, time.Time) error
			}); ok {
				for _, kind := range []string{"server", "image", "revalidation", "warmer"} {
					name := s.functionName(app, kind)
					if err := cleaner.DeleteRelease(ctx, name, "r"+d.ID); err != nil {
						return err
					}
					if err := cleaner.CleanupVersions(ctx, name, time.Now().Add(-releaseRetention)); err != nil {
						return err
					}
				}
			}
			prefix := d.RuntimeConfigPrefix
			if prefix == "" {
				prefix = s.paramPrefix(app) + "/releases/" + d.ID
			}
			if prefix != "" {
				if err := s.aws.SSM.DeleteByPrefix(ctx, prefix+"/"); err != nil {
					return err
				}
			}
			if d.Artifact != "" {
				used, err := st.ArtifactReferenced(ctx, d.Artifact, d.ID)
				if err != nil {
					return err
				}
				if !used {
					if err := s.aws.Sites.DeletePrefix(ctx, s.cfg.CDNSitesBucket, d.Artifact+"/"); err != nil {
						return err
					}
				}
			}
			now := time.Now()
			d.ResourcesPrunedAt = &now
			return s.store.UpdateDeployment(ctx, d)
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	// Serialize expiry against publication reservations, so a key cannot be
	// deleted while a new release is adopting it. Production uses a DB lock.
	if locker, ok := s.store.(workerLocker); ok && s.edgeReady() {
		err = locker.WithWorkerLock(ctx, "edge/publication", func(ctx context.Context) error {
			keys, err := st.ExpiredRoutingKeys(ctx, time.Now().Add(-releaseRetention))
			if err != nil {
				return err
			}
			for _, key := range keys {
				if err := s.aws.KeyValues.Delete(ctx, key.Key); err != nil {
					return err
				}
				if key.ObjectKey != "" {
					if cleaner, ok := s.aws.Sites.(interface {
						DeleteObject(context.Context, string, string) error
					}); ok {
						if err := cleaner.DeleteObject(ctx, s.cfg.CDNSitesBucket, key.ObjectKey); err != nil {
							return err
						}
					}
				}
				if err := st.DeleteRoutingKey(ctx, key.Key); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
