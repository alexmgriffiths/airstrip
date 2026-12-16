package deploy

import (
	"context"
	"errors"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

type spendingStore interface {
	SetBillingWorkload(context.Context, string, string, bool) error
	BillingWorkloadSuspended(context.Context, string) (bool, error)
	SetComputeUsage(context.Context, domain.App, int, time.Time) error
}

// ControlBillingWorkloads preserves desired app sizing and schedules. Cloud
// operations are idempotently reasserted while a workspace remains suspended.
func (s *Service) ControlBillingWorkloads(ctx context.Context, ws string, suspend bool) error {
	if s.aws == nil {
		return nil
	}
	st, ok := s.store.(spendingStore)
	if !ok {
		return errors.New("spending persistence unavailable")
	}
	apps, err := s.store.ListApps(ctx, ws)
	if err != nil {
		return err
	}
	var failures []error
	for _, app := range apps {
		err := s.withAppLock(ctx, app.ID, func(ctx context.Context) error {
			current, err := s.store.GetAppByID(ctx, app.ID)
			if err != nil {
				return err
			}
			app = current
			was, err := st.BillingWorkloadSuspended(ctx, app.ID)
			if err != nil {
				return err
			}
			if !suspend && !was {
				return nil
			}
			if app.Status == domain.AppStatusDeleting {
				return nil
			}
			if s.aws.Workloads == nil {
				return errors.New("workload controls unavailable")
			}
			if suspend {
				// Persist intent even if the next cloud call fails. Resume cannot miss it.
				if err := st.SetBillingWorkload(ctx, ws, app.ID, true); err != nil {
					return err
				}
				deps, err := s.store.ListInProgress(ctx)
				if err != nil {
					return err
				}
				for _, d := range deps {
					if d.AppID != app.ID {
						continue
					}
					if d.BuildID != "" && d.BuildStatus == domain.PhaseRunning {
						if err := s.aws.Build.Stop(ctx, d.BuildID); err != nil {
							return err
						}
					}
					if !d.GenerationPlanned && d.RolloutStatus == domain.PhaseRunning && d.RolloutDriver != "ecs" && d.RolloutDriver != "ecs-cancel" {
						status, err := s.aws.Stacks.Status(ctx, s.stackName(app))
						if err != nil {
							return err
						}
						if status.State == awsx.StackInProgress {
							if app.Status == domain.AppStatusNew {
								err = s.aws.Stacks.Delete(ctx, s.stackName(app))
							} else {
								err = s.aws.Stacks.CancelUpdate(ctx, s.stackName(app))
							}
							if err != nil {
								return err
							}
						}
					}
					if err := s.fail(ctx, d, "Workspace paused by billing controls"); err != nil {
						return err
					}
				}
				if err := s.suspendGenerations(ctx, app); err != nil {
					return err
				}
			}
			live, err := s.store.LiveDeployment(ctx, app.ID)
			if errors.Is(err, store.ErrNotFound) {
				return st.SetBillingWorkload(ctx, ws, app.ID, suspend)
			}
			if err != nil {
				return err
			}
			applied := app
			if live.RolloutApp != nil {
				applied = *live.RolloutApp
			}
			replicas := applied.Replicas
			if suspend {
				replicas = 0
			}
			if applied.Runtime.OrDefault() != domain.RuntimeContainer {
				if err := s.publishReleasePointer(ctx, applied, live, suspend || replicas == 0, false); err != nil {
					return err
				}
			}
			if applied.Runtime.OrDefault() == domain.RuntimeContainer && app.Kind != domain.AppKindJob {
				if err := s.aws.Workloads.SetReplicas(ctx, s.cfg.ECSCluster, s.serviceName(applied), replicas); err != nil {
					return err
				}
			}
			if applied.Runtime.OrDefault() == domain.RuntimeServerless {
				for _, kind := range s.functionKinds(applied) {
					n := 2
					if kind == "warmer" {
						n = 1
					}
					if kind == "server" {
						n = reservedConcurrency(applied.Tier)
					}
					if suspend {
						n = 0
					}
					if err := s.aws.Workloads.SetConcurrency(ctx, s.functionName(applied, kind), n); err != nil {
						return err
					}
				}
				if applied.Tier == domain.TierReliable {
					if err := s.aws.Workloads.SetSchedule(ctx, s.serviceName(applied)+"-warmer", !suspend && replicas > 0); err != nil {
						return err
					}
				}
			}
			jobs, err := s.store.ListCronJobs(ctx, app.ID)
			if err != nil {
				return err
			}
			for _, job := range jobs {
				if err := s.aws.Workloads.SetSchedule(ctx, s.jobScheduleName(app, job.Name), !suspend && job.Enabled); err != nil {
					return err
				}
			}
			if suspend {
				tasks, err := s.aws.Tasks.ListTasks(ctx, s.cfg.ECSCluster, false)
				if err != nil {
					return err
				}
				for _, task := range tasks {
					if task.Family == s.serviceName(app) || strings.HasSuffix(task.Family, "/"+s.serviceName(app)) {
						if err := s.aws.Tasks.StopTask(ctx, s.cfg.ECSCluster, task.ARN, "Workspace billing suspension"); err != nil {
							return err
						}
					}
				}
			}
			if err := st.SetComputeUsage(ctx, applied, replicas, time.Now()); err != nil {
				return err
			}
			return st.SetBillingWorkload(ctx, ws, app.ID, suspend)
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Suspension includes candidates and retiring compute. Resume deliberately
// restores only the committed live release in ControlBillingWorkloads.
func (s *Service) suspendGenerations(ctx context.Context, app domain.App) error {
	st, ok := s.store.(generationStore)
	if !ok {
		return nil
	}
	claims, err := st.ResourceClaims(ctx, app.ID)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	var failures []error
	for _, c := range claims {
		if c.Kind != "compute" {
			continue
		}
		names[c.Name] = true
		if _, serverless := c.Units["lambda_reserved"]; serverless {
			for _, kind := range []string{"server", "image", "revalidation", "warmer"} {
				failures = append(failures, s.aws.Workloads.SetConcurrency(ctx, c.Name+"-"+kind, 0))
			}
			failures = append(failures, s.aws.Workloads.SetSchedule(ctx, c.Name+"-warmer", false))
		} else {
			failures = append(failures, s.aws.Workloads.SetReplicas(ctx, s.cfg.ECSCluster, c.Name, 0))
		}
	}
	tasks, err := s.aws.Tasks.ListTasks(ctx, s.cfg.ECSCluster, false)
	if err != nil {
		failures = append(failures, err)
	} else {
		for _, task := range tasks {
			family := task.Family
			if i := strings.LastIndex(family, "/"); i >= 0 {
				family = family[i+1:]
			}
			if names[family] {
				failures = append(failures, s.aws.Tasks.StopTask(ctx, s.cfg.ECSCluster, task.ARN, "Workspace billing suspension"))
			}
		}
	}
	return errors.Join(failures...)
}
