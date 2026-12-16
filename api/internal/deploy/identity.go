package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

// Increment when the platform builder/adapter contract changes. Legacy
// commit-only artifacts and pre-isolation caches are intentionally not reused.
const builderVersion = "versioned-resources-v3"

func hashJSON(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *Service) buildKey(ctx context.Context, a domain.App, sha string) (string, error) {
	vars, err := s.store.ListEnvVars(ctx, a.ID)
	if err != nil {
		return "", err
	}
	vars = append([]domain.EnvVar(nil), vars...)
	sort.Slice(vars, func(i, j int) bool { return vars[i].Key < vars[j].Key })
	return sha + "-" + hashJSON(struct {
		Version, Runtime, Framework, Builder, Root, Build, Start, Output, Mode string
		Vars                                                                   []domain.EnvVar
	}{builderVersion, string(a.Runtime.OrDefault()), a.Framework, string(a.Builder), a.RootDir, a.BuildCommand, a.StartCommand, a.OutputDir, a.StaticMode, vars})[:20], nil
}

func (s *Service) configHash(ctx context.Context, a domain.App) (string, error) {
	return s.configHashWithBuild(ctx, a, "")
}
func (s *Service) configHashWithBuild(ctx context.Context, a domain.App, build string) (string, error) {
	key, err := s.buildKey(ctx, a, "")
	if err != nil {
		return "", err
	}
	if build != "" {
		if i := strings.LastIndex(build, "-"); i >= 0 {
			key = build[i:]
		}
	}
	jobs, err := s.store.ListCronJobs(ctx, a.ID)
	if err != nil {
		return "", err
	}
	type cronConfig struct {
		Name, Expression, Command string
		Timeout                   int
		Enabled                   bool
	}
	cron := make([]cronConfig, 0, len(jobs))
	for _, j := range jobs {
		cron = append(cron, cronConfig{j.Name, j.ScheduleExpr, j.Command, j.TimeoutMinutes, j.Enabled})
	}
	sort.Slice(cron, func(i, j int) bool { return cron[i].Name < cron[j].Name })
	// Infrastructure-owned state and display metadata are deliberately absent.
	return hashJSON(struct {
		Build                                  string
		CPU, Memory, Replicas, Port, Retention int
		Health, Mode                           string
		DB, Cache, Storage, Auth               bool
		Tier                                   domain.AppTier
		Jobs                                   []cronConfig
	}{key, a.CPU, a.MemoryMB, a.Replicas, a.Port, a.StorageRetentionDays, a.HealthPath, a.StaticMode, a.HasDatabase, a.HasCache, a.HasStorage, a.RequireAuth, a.Tier, cron}), nil
}

type workerLocker interface {
	WithWorkerLock(context.Context, string, func(context.Context) error) error
}

func (s *Service) withAppLock(ctx context.Context, id string, fn func(context.Context) error) error {
	if locker, ok := s.store.(workerLocker); ok {
		err := locker.WithWorkerLock(ctx, "deployment/"+id, fn)
		if errors.Is(err, store.ErrConflict) {
			return ErrBusy
		}
		return err
	}
	return fn(ctx) // in-memory test stores are driven synchronously
}

// Reconcile changes saved after a rollout started. Compare against the last
// attempted configuration so a failed rollout is not retried indefinitely.
func (s *Service) reconcileSettings(ctx context.Context) {
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		return
	}
	for _, app := range apps {
		if app.Status != domain.AppStatusActive {
			continue
		}
		busy, err := s.store.HasInProgress(ctx, app.ID)
		if err != nil || busy {
			continue
		}
		deps, err := s.store.ListDeployments(ctx, app.ID, 1)
		if err != nil || len(deps) == 0 {
			continue
		}
		last := deps[0]
		if last.ConfigHash == "" {
			continue
		} // legacy rows have no recorded applied shape
		desired, err := s.configHash(ctx, app)
		vars, varErr := s.store.ListEnvVars(ctx, app.ID)
		if varErr != nil {
			continue
		}
		sort.Slice(vars, func(i, j int) bool { return vars[i].Key < vars[j].Key })
		envMatches := last.RuntimeEnvHash == "" || last.RuntimeEnvHash == hashJSON(vars)
		if err != nil || desired == last.ConfigHash && envMatches {
			continue
		}
		if err := s.redeployLive(ctx, app, "platform", "Apply pending settings"); err != nil {
			s.log.Warn("reconcile settings", "app", app.ID, "err", err)
		}
	}
}
