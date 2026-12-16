package deploy

import (
	"context"
	"fmt"
	"sort"

	"airstrip/api/internal/domain"
)

// A published version references an immutable parameter subtree. Rotating an
// app variable can no longer change an older release on its next cold start.
func (s *Service) snapshotRuntimeConfig(ctx context.Context, app domain.App, d *domain.Deployment) error {
	if locker, ok := s.store.(workerLocker); ok {
		return locker.WithWorkerLock(ctx, "env/"+app.ID, func(ctx context.Context) error { return s.snapshotRuntimeConfigOwned(ctx, app, d) })
	}
	return s.snapshotRuntimeConfigOwned(ctx, app, d)
}
func (s *Service) snapshotRuntimeConfigOwned(ctx context.Context, app domain.App, d *domain.Deployment) error {
	if d.RuntimeConfigPrefix != "" {
		return nil
	}
	prefix := s.paramPrefix(app) + "/releases/" + d.ID
	if err := s.aws.SSM.DeleteByPrefix(ctx, prefix+"/"); err != nil {
		return err
	}
	before, err := s.store.ListEnvVars(ctx, app.ID)
	if err != nil {
		return err
	}
	sort.Slice(before, func(i, j int) bool { return before[i].Key < before[j].Key })
	if d.GenerationPlanned {
		units := int64(len(before))
		if app.Runtime.OrDefault() == domain.RuntimeServerless {
			units++
		}
		if err := s.reserveClaims(ctx, app, []domain.ResourceClaim{s.claim(app, *d, "parameters", prefix, map[string]int64{"ssm_parameters": units})}); err != nil {
			return err
		}
	}
	keys := make([]string, 0, len(before))
	for _, v := range before {
		value, err := s.aws.SSM.GetSecure(ctx, s.paramPrefix(app)+"/"+v.Key)
		if err != nil {
			return err
		}
		if err := s.aws.SSM.PutSecure(ctx, prefix+"/"+v.Key, value, s.tags(app)); err != nil {
			return err
		}
		keys = append(keys, v.Key)
	}
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		key, err := s.originSecret(ctx, app)
		if err != nil {
			return err
		}
		if err := s.aws.SSM.PutSecure(ctx, prefix+"/PLATFORM_ORIGIN_SECRET", key, s.tags(app)); err != nil {
			return err
		}
	}
	after, err := s.store.ListEnvVars(ctx, app.ID)
	if err != nil {
		return err
	}
	sort.Slice(after, func(i, j int) bool { return after[i].Key < after[j].Key })
	if hashJSON(before) != hashJSON(after) {
		if err := s.aws.SSM.DeleteByPrefix(ctx, prefix); err != nil {
			return err
		}
		return fmt.Errorf("variables changed while preparing the release; retrying snapshot")
	}
	d.RuntimeConfigPrefix, d.RuntimeKeys, d.RuntimeEnvHash = prefix, keys, hashJSON(after)
	return s.store.UpdateDeployment(ctx, *d)
}
