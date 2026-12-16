package deploy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/schedule"
	"airstrip/api/internal/stacktemplate"
	"airstrip/api/internal/store"
)

// Scheduled jobs. A job is a command run inside the app's own image on a
// schedule, as a one-off ECS task started by EventBridge Scheduler: same
// image, variables, database and roles as the service, nothing shared with
// it. The schedules live in the app's stack, so changing them is a stack
// update with the live image (no rebuild). The control plane records every
// run and stops one that outlives the job's limit.

var (
	ErrBadJob = errors.New("invalid job")

	jobNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)
)

const (
	defaultJobTimeout = 60
	maxJobTimeout     = 360
	jobRunRetention   = 30 * 24 * time.Hour
)

// JobInput is what the API accepts for a job.
type JobInput struct {
	Name           string
	Schedule       string
	Command        string
	TimeoutMinutes int
	Enabled        *bool
}

// CronStore is the slice of the store the job code needs beyond the deploy
// Store interface. *store.Store satisfies it; the fake in tests does not
// need to, since no test drives jobs.
type CronStore interface {
	CreateCronJob(ctx context.Context, j *domain.CronJob) error
	UpdateCronJob(ctx context.Context, j domain.CronJob) error
	DeleteCronJob(ctx context.Context, appID, name string) error
	GetCronJob(ctx context.Context, appID, name string) (domain.CronJob, error)
	ListCronJobs(ctx context.Context, appID string) ([]domain.CronJob, error)
	UpsertCronRun(ctx context.Context, r domain.CronRun) error
	ListCronRuns(ctx context.Context, appID string, limit int) ([]domain.CronRun, error)
	ListRunningCronRuns(ctx context.Context) ([]domain.CronRun, error)
	PruneCronRuns(ctx context.Context, olderThan time.Duration) error
}

func (s *Service) cronStore() (CronStore, error) {
	cs, ok := s.store.(CronStore)
	if !ok {
		return nil, errors.New("scheduled jobs are not available on this store")
	}
	return cs, nil
}

func (s *Service) ListJobs(ctx context.Context, app domain.App) ([]domain.CronJob, error) {
	cs, err := s.cronStore()
	if err != nil {
		return nil, err
	}
	return cs.ListCronJobs(ctx, app.ID)
}

func (s *Service) ListJobRuns(ctx context.Context, app domain.App, limit int) ([]domain.CronRun, error) {
	cs, err := s.cronStore()
	if err != nil {
		return nil, err
	}
	return cs.ListCronRuns(ctx, app.ID, limit)
}

// CreateJob validates, stores, and applies the schedule to the running stack.
func (s *Service) CreateJob(ctx context.Context, actor domain.User, app domain.App, in JobInput) (domain.CronJob, error) {
	cs, err := s.cronStore()
	if err != nil {
		return domain.CronJob{}, err
	}
	name := strings.TrimSpace(strings.ToLower(in.Name))
	if !jobNameRe.MatchString(name) {
		return domain.CronJob{}, fmt.Errorf("%w: the name is lowercase letters, digits and dashes, up to 20 characters", ErrBadJob)
	}
	if len(s.jobScheduleName(app, name)) > 64 {
		return domain.CronJob{}, fmt.Errorf("%w: the app and job names together are too long; pick a shorter job name", ErrBadJob)
	}
	existing, err := cs.ListCronJobs(ctx, app.ID)
	if err != nil {
		return domain.CronJob{}, err
	}
	if maxJobs := domain.LimitsFor(app.Tier).MaxJobs; len(existing) >= maxJobs {
		return domain.CronJob{}, fmt.Errorf("%w: an app on the %s tier can have up to %d jobs.%s", ErrBadJob, tierOf(app), maxJobs, domain.RaiseTier(app.Tier))
	}
	job := domain.CronJob{AppID: app.ID, Name: name, TimeoutMinutes: defaultJobTimeout, Enabled: true, CreatedBy: actor.Email}
	if err := applyJobInput(&job, in); err != nil {
		return domain.CronJob{}, err
	}
	if err := cs.CreateCronJob(ctx, &job); err != nil {
		return domain.CronJob{}, err
	}
	s.audit(ctx, actor, "job.create", &app, map[string]any{"job": job.Name, "schedule": job.ScheduleText, "command": job.Command})
	s.applyJobs(ctx, app, actor.Email)
	return job, nil
}

func (s *Service) UpdateJob(ctx context.Context, actor domain.User, app domain.App, name string, in JobInput) (domain.CronJob, error) {
	cs, err := s.cronStore()
	if err != nil {
		return domain.CronJob{}, err
	}
	job, err := cs.GetCronJob(ctx, app.ID, name)
	if err != nil {
		return domain.CronJob{}, err
	}
	if err := applyJobInput(&job, in); err != nil {
		return domain.CronJob{}, err
	}
	if err := cs.UpdateCronJob(ctx, job); err != nil {
		return domain.CronJob{}, err
	}
	s.audit(ctx, actor, "job.update", &app, map[string]any{"job": job.Name, "schedule": job.ScheduleText, "enabled": job.Enabled})
	s.applyJobs(ctx, app, actor.Email)
	return job, nil
}

func (s *Service) DeleteJob(ctx context.Context, actor domain.User, app domain.App, name string) error {
	cs, err := s.cronStore()
	if err != nil {
		return err
	}
	if app.Kind == domain.AppKindJob && name == domain.JobAppRunName {
		return fmt.Errorf("%w: this app is the job; pause it instead, or delete the app", ErrBadJob)
	}
	if err := cs.DeleteCronJob(ctx, app.ID, name); err != nil {
		return err
	}
	s.audit(ctx, actor, "job.delete", &app, map[string]any{"job": name})
	s.applyJobs(ctx, app, actor.Email)
	return nil
}

// RunJob starts one run right now, outside the schedule.
func (s *Service) RunJob(ctx context.Context, actor domain.User, app domain.App, name string) (domain.CronRun, error) {
	if err := s.billingCheck(ctx, app.WorkspaceID); err != nil {
		return domain.CronRun{}, err
	}
	if s.aws == nil {
		return domain.CronRun{}, ErrAWSUnavailable
	}
	cs, err := s.cronStore()
	if err != nil {
		return domain.CronRun{}, err
	}
	job, err := cs.GetCronJob(ctx, app.ID, name)
	if err != nil {
		return domain.CronRun{}, err
	}
	if _, err := s.store.LiveDeployment(ctx, app.ID); errors.Is(err, store.ErrNotFound) {
		return domain.CronRun{}, ErrNoImage
	}
	service := s.serviceName(app)
	arn, err := s.aws.Tasks.RunTask(ctx, s.cfg.ECSCluster, service, service, stacktemplate.JobGroup(job.Name), jobCommand(app, job))
	if err != nil {
		return domain.CronRun{}, err
	}
	run := domain.CronRun{
		TaskARN: arn, AppID: app.ID, JobName: job.Name,
		Trigger: "manual", TriggeredBy: actor.Email,
		Status: domain.CronRunRunning, StartedAt: time.Now(),
	}
	if err := cs.UpsertCronRun(ctx, run); err != nil {
		return domain.CronRun{}, err
	}
	s.audit(ctx, actor, "job.run", &app, map[string]any{"job": job.Name, "task": run.TaskID()})
	return run, nil
}

func applyJobInput(job *domain.CronJob, in JobInput) error {
	if in.Schedule != "" || job.ScheduleExpr == "" {
		n, err := schedule.Normalize(in.Schedule)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBadJob, err)
		}
		job.Schedule, job.ScheduleExpr, job.ScheduleText = strings.TrimSpace(in.Schedule), n.Expression, n.Text
	}
	// A job app's "run" job has no command of its own: it runs the app's
	// start command (or the image's default), so empty is right there.
	if in.Command != "" || (job.Command == "" && job.Name != domain.JobAppRunName) {
		cmd := strings.TrimSpace(in.Command)
		if cmd == "" {
			return fmt.Errorf("%w: the command is empty", ErrBadJob)
		}
		if len(cmd) > 1000 {
			return fmt.Errorf("%w: the command is too long", ErrBadJob)
		}
		job.Command = cmd
	}
	if in.TimeoutMinutes != 0 {
		if in.TimeoutMinutes < 1 || in.TimeoutMinutes > maxJobTimeout {
			return fmt.Errorf("%w: the time limit is between 1 and %d minutes", ErrBadJob, maxJobTimeout)
		}
		job.TimeoutMinutes = in.TimeoutMinutes
	}
	if in.Enabled != nil {
		job.Enabled = *in.Enabled
	}
	return nil
}

// applyJobs re-renders the stack with the live image so the schedules match
// the table. Nothing to do before the first deployment: the first rollout
// renders them. A deployment already in flight renders them too.
func (s *Service) applyJobs(ctx context.Context, app domain.App, by string) {
	live, err := s.store.LiveDeployment(ctx, app.ID)
	if err != nil {
		return
	}
	if busy, err := s.store.HasInProgress(ctx, app.ID); err != nil || busy {
		return
	}
	if _, err := s.Trigger(ctx, app, domain.TriggerManual, by, live.CommitSHA, "Update scheduled jobs", live.ImageURI); err != nil {
		s.log.Warn("apply jobs", "app", app.Name, "err", err)
	}
}

// templateJobs converts stored jobs into what the template renders.
func templateJobs(app domain.App, jobs []domain.CronJob) []stacktemplate.Job {
	if len(jobs) == 0 {
		return nil
	}
	out := make([]stacktemplate.Job, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, stacktemplate.Job{Name: j.Name, Schedule: j.ScheduleExpr, Command: jobCommand(app, j), Enabled: j.Enabled})
	}
	return out
}

// jobCommand is the container command for a job. Buildpack images carry a
// shell and the CNB launcher sets the buildpack environment up around
// whatever is run, so "sh -c" gives people the command line they expect.
// A Dockerfile image may be distroless, so its command is exec'd directly,
// split on whitespace with quotes honored.
func jobCommand(app domain.App, j domain.CronJob) []string {
	cmd := j.Command
	if app.Kind == domain.AppKindJob && j.Name == domain.JobAppRunName {
		cmd = app.StartCommand
	}
	if strings.TrimSpace(cmd) == "" {
		return nil // the image's own entrypoint and command
	}
	if app.Builder == domain.BuilderDockerfile {
		return SplitCommand(cmd)
	}
	return []string{"sh", "-c", cmd}
}

// SplitCommand splits a command line into arguments the way a shell would
// for the simple cases: whitespace-separated, single or double quotes
// grouping, backslash escaping inside double quotes.
func SplitCommand(line string) []string {
	var args []string
	var cur strings.Builder
	inArg := false
	quote := rune(0)
	for i := 0; i < len(line); i++ {
		c := rune(line[i])
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
			} else {
				cur.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote = c
			inArg = true
		case c == ' ' || c == '\t' || c == '\n':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(c)
			inArg = true
		}
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args
}

// WatchJobs follows every job task in the cluster: records runs the
// scheduler started, finishes runs that stopped, and stops any run past its
// job's time limit. Every interval until ctx ends.
func (s *Service) WatchJobs(ctx context.Context, interval time.Duration) {
	if s.aws == nil {
		return
	}
	cs, err := s.cronStore()
	if err != nil {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := s.watchJobs(ctx, cs); err != nil && ctx.Err() == nil {
			s.log.Warn("job watcher", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) watchJobs(ctx context.Context, cs CronStore) error {
	jobs, err := cs.ListCronJobs(ctx, "")
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		return nil
	}
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		return err
	}
	appByFamily := make(map[string]domain.App, len(apps))
	for _, a := range apps {
		appByFamily[s.serviceName(a)] = a
	}
	jobByKey := make(map[string]domain.CronJob, len(jobs))
	for _, j := range jobs {
		jobByKey[j.AppID+"/"+j.Name] = j
	}

	running, err := s.aws.Tasks.ListTasks(ctx, s.cfg.ECSCluster, false)
	if err != nil {
		return err
	}
	stopped, err := s.aws.Tasks.ListTasks(ctx, s.cfg.ECSCluster, true)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, task := range append(running, stopped...) {
		jobName, ok := strings.CutPrefix(task.Group, "job:")
		if !ok {
			continue
		}
		app, ok := appByFamily[task.Family]
		if !ok {
			continue
		}
		run := domain.CronRun{
			TaskARN: task.ARN, AppID: app.ID, JobName: jobName,
			Trigger: "schedule", TriggeredBy: "scheduler",
			Status: domain.CronRunRunning, StartedAt: task.StartedAt,
		}
		if run.StartedAt.IsZero() {
			run.StartedAt = task.CreatedAt
		}
		if run.StartedAt.IsZero() {
			run.StartedAt = now
		}
		if task.LastStatus == "STOPPED" {
			run.Status, run.Reason = verdict(task)
			run.ExitCode = task.ExitCode
			if !task.StoppedAt.IsZero() {
				stoppedAt := task.StoppedAt
				run.StoppedAt = &stoppedAt
			}
		} else if job, ok := jobByKey[app.ID+"/"+jobName]; ok {
			limit := time.Duration(job.TimeoutMinutes) * time.Minute
			if job.TimeoutMinutes > 0 && now.Sub(run.StartedAt) > limit {
				reason := fmt.Sprintf("timed out: exceeded the job's %d-minute limit", job.TimeoutMinutes)
				if err := s.aws.Tasks.StopTask(ctx, s.cfg.ECSCluster, task.ARN, reason); err != nil {
					s.log.Warn("stop overrunning job", "app", app.Name, "job", jobName, "err", err)
				} else {
					run.Status, run.Reason = domain.CronRunTimedOut, reason
					stoppedAt := now
					run.StoppedAt = &stoppedAt
					s.log.Info("stopped overrunning job", "app", app.Name, "job", jobName, "task", run.TaskID())
				}
			}
		}

		if task.LastStatus == "STOPPED" && !task.CreatedAt.IsZero() && !task.StoppedAt.IsZero() && task.CPU > 0 {
			if usage, ok := s.store.(jobUsageStore); ok {
				if err := usage.ObserveJobUsage(ctx, app.Slug, domain.JobUsage{TaskARN: task.ARN, CPU: task.CPU, CreatedAt: task.CreatedAt, StartedAt: task.StartedAt, StoppedAt: task.StoppedAt}); err != nil {
					return err
				}
			}
		}

		if err := cs.UpsertCronRun(ctx, run); err != nil {
			return err
		}
	}
	return cs.PruneCronRuns(ctx, jobRunRetention)
}

// verdict reads a stopped task: exit 0 is success, any other exit is a
// failure, and a stop with no exit code is whatever stopped it.
func verdict(task awsx.TaskInfo) (domain.CronRunStatus, string) {
	if strings.HasPrefix(task.StoppedReason, "timed out: exceeded") {
		return domain.CronRunTimedOut, task.StoppedReason
	}
	if task.ExitCode != nil {
		if *task.ExitCode == 0 {
			return domain.CronRunSucceeded, ""
		}
		return domain.CronRunFailed, fmt.Sprintf("exited with code %d", *task.ExitCode)
	}
	return domain.CronRunStopped, task.StoppedReason
}

// tierOf is the app's tier for a message, defaulting to standard for an
// app stored before tiers existed.
func tierOf(app domain.App) domain.AppTier {
	if app.Tier == "" {
		return domain.TierStandard
	}
	return app.Tier
}

// checkJobsFitTier refuses a tier change that would leave the app with
// more scheduled jobs than the tier it is moving to allows.
func (s *Service) checkJobsFitTier(ctx context.Context, app domain.App) error {
	cs, err := s.cronStore()
	if err != nil {
		return nil // no job storage on this store; nothing to check
	}
	jobs, err := cs.ListCronJobs(ctx, app.ID)
	if err != nil {
		return err
	}
	n := len(jobs)
	if app.Kind == domain.AppKindJob && n > 0 {
		n-- // the app's own schedule is not one of its jobs
	}
	if maxJobs := domain.LimitsFor(app.Tier).MaxJobs; n > maxJobs {
		return fmt.Errorf("%w: the app has %d scheduled jobs and the %s tier allows %d; delete some first", ErrBadJob, n, tierOf(app), maxJobs)
	}
	return nil
}
