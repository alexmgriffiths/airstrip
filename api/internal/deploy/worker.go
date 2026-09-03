package deploy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"runway/api/internal/awsx"
	"runway/api/internal/detect"
	"runway/api/internal/domain"
	"runway/api/internal/notify"
	"runway/api/internal/scan"
	"runway/api/internal/stacktemplate"
	"runway/api/internal/store"
)

// Run drives every in-progress deployment and every pending deletion until
// ctx is cancelled. State lives in Postgres, so a restart resumes where it
// left off. One control plane replica runs this; if that ever changes, add
// a lease.
func (s *Service) Run(ctx context.Context, interval time.Duration) {
	if s.aws == nil {
		s.log.Info("deploy worker disabled: AWS not configured")
		return
	}
	s.log.Info("deploy worker started", "interval", interval)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) tick(ctx context.Context) {
	deps, err := s.store.ListInProgress(ctx)
	if err != nil {
		s.log.Error("list in-progress deployments", "err", err)
		return
	}
	for _, d := range deps {
		if ctx.Err() != nil {
			return
		}
		if err := s.step(ctx, d); err != nil {
			s.log.Error("deployment step failed", "deployment", d.ID, "err", err)
		}
	}
	deleting, err := s.store.ListAppsByStatus(ctx, domain.AppStatusDeleting)
	if err != nil {
		s.log.Error("list deleting apps", "err", err)
		return
	}
	for _, app := range deleting {
		if err := s.finishDelete(ctx, app); err != nil {
			s.log.Error("app deletion step failed", "app", app.Name, "err", err)
		}
	}
}

// step advances one deployment by at most one state transition.
func (s *Service) step(ctx context.Context, d domain.Deployment) error {
	app, err := s.store.GetAppByID(ctx, d.AppID)
	if errors.Is(err, store.ErrNotFound) {
		return s.fail(ctx, d, "app no longer exists")
	}
	if err != nil {
		return err
	}
	if app.Status == domain.AppStatusDeleting {
		return s.fail(ctx, d, "app is being deleted")
	}
	// The allowlist is checked on every deployment, not only at creation:
	// removing a rule stops the apps behind it, visibly, on their next push.
	if d.BuildStatus == domain.PhasePending || (d.BuildStatus == domain.PhaseSkipped && d.RolloutStatus == domain.PhasePending) {
		if err := s.repoAllowed(ctx, app.RepoFullName); errors.Is(err, ErrRepoNotAllowed) {
			s.audit(ctx, domain.User{}, "deploy.blocked", &app, map[string]any{"number": d.Number, "repo": app.RepoFullName, "reason": "allowlist"})
			return s.fail(ctx, d, "This repository is no longer on the allowlist, so it cannot deploy. An admin can add it back under Admin → Deployable repositories.")
		} else if err != nil {
			return err
		}
	}

	switch {
	case d.BuildStatus == domain.PhasePending:
		// The repo's runway.json owns whatever it mentions, on every build.
		if updated, err := s.applyRepoConfig(ctx, app, d); err != nil {
			s.log.Warn("runway.json not applied", "app", app.Name, "err", err)
		} else {
			app = updated
		}
		return s.startBuild(ctx, app, d)
	case d.BuildStatus == domain.PhaseRunning:
		return s.pollBuild(ctx, app, d)
	case d.RolloutStatus == domain.PhasePending:
		return s.startRollout(ctx, app, d)
	case d.RolloutStatus == domain.PhaseRunning:
		return s.pollRollout(ctx, app, d)
	}
	return s.fail(ctx, d, fmt.Sprintf("deployment in unexpected state build=%s rollout=%s", d.BuildStatus, d.RolloutStatus))
}

func (s *Service) fail(ctx context.Context, d domain.Deployment, reason string) error {
	now := time.Now()
	if d.BuildStatus == domain.PhasePending || d.BuildStatus == domain.PhaseRunning {
		d.BuildStatus = domain.PhaseFailed
	}
	if d.RolloutStatus != domain.PhaseSucceeded {
		if d.BuildStatus == domain.PhaseFailed && d.RolloutStatus == domain.PhasePending {
			d.RolloutStatus = domain.PhaseSkipped
		} else {
			d.RolloutStatus = domain.PhaseFailed
		}
	}
	d.StackEvent = reason
	d.FinishedAt = &now
	s.log.Warn("deployment failed", "deployment", d.ID, "reason", reason)
	_ = s.aws.SSM.Delete(ctx, s.tokenParam(d))
	if app, err := s.store.GetAppByID(ctx, d.AppID); err == nil {
		s.notifyDeployment(ctx, app, d, notify.EventFailed, reason)
	}
	if err := s.store.UpdateDeployment(ctx, d); err != nil {
		return err
	}
	s.startPending(ctx, d.AppID)
	return nil
}

// startPending deploys the push that arrived during the deployment that
// just ended, if there was one.
func (s *Service) startPending(ctx context.Context, appID string) {
	app, err := s.store.GetAppByID(ctx, appID)
	if err != nil || app.PendingSHA == "" || app.Status == domain.AppStatusDeleting {
		return
	}
	sha, msg := app.PendingSHA, app.PendingMessage
	if err := s.store.SetPendingPush(ctx, app.ID, "", ""); err != nil {
		s.log.Error("clear pending push", "app", app.Name, "err", err)
		return
	}
	d, err := s.Trigger(ctx, app, domain.TriggerPush, "github", sha, msg, "")
	if err != nil {
		s.log.Error("deploy queued push", "app", app.Name, "err", err)
		return
	}
	s.audit(ctx, domain.User{}, "deploy.push", &app, map[string]any{"number": d.Number, "sha": sha, "queued": true})
}

// --- build -------------------------------------------------------------------

func (s *Service) startBuild(ctx context.Context, app domain.App, d domain.Deployment) error {
	if !s.gh.Configured() {
		return s.fail(ctx, d, "GitHub App is not configured")
	}
	// App image tags are immutable and named after the commit. If this
	// commit was already built and pushed (a retry after a failed rollout,
	// "Deploy now" on the current head), a rebuild would only fail at the
	// push, so reuse the image and go straight to the rollout. An image in
	// the registry passed the scan when it was built.
	if digest, err := s.aws.Images.Digest(ctx, s.imageRepo(app), d.CommitSHA); err == nil && digest != "" {
		t := true
		d.ScanPassed = &t
		d.ImageURI = digest
		d.BuildStatus = domain.PhaseSkipped
		d.StackEvent = "Reused the image already built for this commit"
		s.log.Info("build skipped: image exists for commit", "app", app.Name, "deployment", d.Number, "image", digest)
		return s.store.UpdateDeployment(ctx, d)
	}
	token, err := s.gh.FreshInstallationToken(ctx, app.InstallationID)
	if err != nil {
		return s.fail(ctx, d, "could not get a GitHub token: "+err.Error())
	}
	if err := s.aws.SSM.PutSecure(ctx, s.tokenParam(d), token, s.tags(app)); err != nil {
		return s.fail(ctx, d, "could not stage the build token: "+err.Error())
	}

	env := map[string]string{
		"REPO_FULL_NAME": app.RepoFullName,
		"COMMIT_SHA":     d.CommitSHA,
		"ROOT_DIR":       app.RootDir,
		"BUILDER":        string(app.Builder),
		"BUILD_COMMAND":  app.BuildCommand,
		"START_COMMAND":  app.StartCommand,
		"IMAGE_REPO":     s.cfg.ECRRegistry + "/" + s.imageRepo(app),
		"RUNWAY_APP":     app.Name,
	}
	for k, v := range detect.BuildEnv(detect.Builder(app.Builder), app.BuildCommand, app.OutputDir) {
		env[k] = v
	}
	// Vulnerability ids an admin allowed: the gate reports them, and does
	// not block on them.
	if rules, err := s.store.ListScanAllowlist(ctx); err != nil {
		return s.fail(ctx, d, "could not read the scan allow list: "+err.Error())
	} else if len(rules) > 0 {
		env["TRIVY_ALLOW"] = scan.AllowEnv(rules)
	}

	buildID, err := s.aws.Build.Start(ctx, s.cfg.CodeBuildProject, env, s.tokenParam(d))
	if err != nil {
		return s.fail(ctx, d, "could not start the build: "+err.Error())
	}
	d.BuildID = buildID
	d.BuildStatus = domain.PhaseRunning
	d.StackEvent = "Building"
	s.log.Info("build started", "app", app.Name, "deployment", d.Number, "build", buildID)
	s.notifyDeployment(ctx, app, d, notify.EventStarted, "")
	return s.store.UpdateDeployment(ctx, d)
}

// rolloutTimeout bounds how long a stack operation may sit in progress. A
// healthy first creation takes two to three minutes; a service whose health
// checks fail is rolled back by the circuit breaker in about ten.
const rolloutTimeout = 25 * time.Minute

// stallRetryMessage marks the one automatic retry after a stalled creation.
const stallRetryMessage = "Retry after a stalled stack creation"

// stallPollInterval is how often the retry checks that the cancelled stack
// is gone; a variable so tests need not wait.
var stallPollInterval = 10 * time.Second

// readingScan is the interim event while the log catches up with the build status.
const readingScan = "Reading scan results"

func (s *Service) pollBuild(ctx context.Context, app domain.App, d domain.Deployment) error {
	res, err := s.aws.Build.Get(ctx, d.BuildID)
	if err != nil {
		return err
	}
	switch res.Status {
	case awsx.BuildInProgress:
		return nil
	case awsx.BuildFailed:
		reason := "Build failed"
		if res.FailedPhase == "POST_BUILD" {
			// The gate wrote its verdict to the log. CloudWatch can lag the
			// build status by a few seconds, so an empty read gets one retry.
			findings, verdict := s.readScan(ctx, res)
			if verdict == nil && d.StackEvent != readingScan {
				d.StackEvent = readingScan
				return s.store.UpdateDeployment(ctx, d)
			}
			d.ScanFindings = findings
			passed := verdict != nil && verdict.Blocked == 0
			d.ScanPassed = &passed
			switch {
			case verdict != nil && verdict.Blocked > 0:
				reason = scan.Summary(findings, true)
			case verdict != nil:
				reason = "The image could not be pushed after a clean security scan; the build log has the details"
			default:
				reason = "The security scan could not run, or the image push failed; the build log has the details"
			}
		} else if res.FailedPhase != "" {
			reason = "Build failed in " + strings.ToLower(res.FailedPhase)
		}
		return s.fail(ctx, d, reason)
	}
	// Succeeded: resolve the digest the buildspec pushed under the commit tag.
	digest, err := s.aws.Images.Digest(ctx, s.imageRepo(app), d.CommitSHA)
	if err != nil {
		return s.fail(ctx, d, "image was not found after the build: "+err.Error())
	}
	_ = s.aws.SSM.Delete(ctx, s.tokenParam(d))
	t := true
	d.ScanPassed = &t
	// A passing scan can still carry findings an admin allowed; keep them
	// on the record so the exception is visible where the deployment is.
	if findings, verdict := s.readScan(ctx, res); verdict != nil && len(findings) > 0 {
		d.ScanFindings = findings
	}
	d.ImageURI = digest
	d.BuildStatus = domain.PhaseSucceeded
	d.StackEvent = "Built"
	s.log.Info("build succeeded", "app", app.Name, "deployment", d.Number, "image", digest)
	return s.store.UpdateDeployment(ctx, d)
}

// readScan pulls the gate's marker lines out of the build log.
func (s *Service) readScan(ctx context.Context, res awsx.BuildResult) ([]domain.ScanFinding, *scan.Verdict) {
	if res.LogGroup == "" || res.LogStream == "" {
		return nil, nil
	}
	lines, err := s.aws.Logs.Grep(ctx, res.LogGroup, res.LogStream, scan.LogFilter, 400)
	if err != nil {
		s.log.Warn("read scan results from build log", "stream", res.LogStream, "err", err)
		return nil, nil
	}
	msgs := make([]string, 0, len(lines))
	for _, l := range lines {
		msgs = append(msgs, l.Message)
	}
	return scan.Parse(msgs)
}

// --- rollout -----------------------------------------------------------------

func (s *Service) spec(app domain.App, imageURI string, keys []string, jobs []domain.CronJob) stacktemplate.Spec {
	return stacktemplate.Spec{
		Jobs:                templateJobs(app, jobs),
		Headless:            app.Kind == domain.AppKindJob,
		Platform:            s.cfg.PlatformName,
		Stage:               s.cfg.Stage,
		AppName:             app.Name,
		Hostname:            s.hostname(app),
		ImageURI:            imageURI,
		Port:                app.Port,
		HealthPath:          app.HealthPath,
		CPU:                 app.CPU,
		MemoryMB:            app.MemoryMB,
		Replicas:            app.Replicas,
		Region:              s.cfg.AWSRegion,
		AccountID:           s.cfg.AWSAccountID,
		VpcID:               s.cfg.VpcID,
		SubnetIDs:           s.cfg.PrivateSubnetIDs,
		ClusterName:         s.cfg.ECSCluster,
		ListenerArn:         s.cfg.AlbListenerArn,
		AlbSgID:             s.cfg.AlbSgID,
		DbSgID:              s.cfg.DbSgID,
		HasDatabase:         app.HasDatabase,
		HasCache:            app.HasCache,
		RequireAuth:         app.RequireAuth,
		HasStorage:          app.HasStorage,
		StorageRetention:    app.StorageRetentionDays,
		ConsoleOrigin:       s.cfg.PublicURL,
		OIDCIssuer:          s.cfg.DexIssuer,
		OIDCClientID:        s.cfg.DexClientID,
		OIDCClientSecretArn: s.cfg.DexClientSecretArn,
		RulePriority:        app.RulePriority,
		SSMParamPrefix:      s.paramPrefix(app),
		SecretKeys:          keys,
		CABundlePath:        caBundlePath(app),
	}
}

// rdsBundleInImage is where the buildspec puts the RDS certificate bundle
// for buildpack and static builds (the app directory becomes /workspace).
// A Dockerfile decides its own layout, so those apps get nothing here.
const rdsBundleInImage = "/workspace/.runway/rds-global-bundle.pem"

func caBundlePath(app domain.App) string {
	if !app.HasDatabase || app.Builder == domain.BuilderDockerfile {
		return ""
	}
	return rdsBundleInImage
}

func (s *Service) startRollout(ctx context.Context, app domain.App, d domain.Deployment) error {
	if d.BuildStatus == domain.PhaseSkipped {
		ev := notify.EventStarted
		if d.Trigger == domain.TriggerRollback {
			ev = notify.EventRolledBack
		}
		s.notifyDeployment(ctx, app, d, ev, "")
	}
	if d.ImageURI == "" {
		return s.fail(ctx, d, "no image to deploy")
	}
	vars, err := s.store.ListEnvVars(ctx, app.ID)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(vars))
	for _, v := range vars {
		keys = append(keys, v.Key)
	}
	jobs, err := s.store.ListCronJobs(ctx, app.ID)
	if err != nil {
		return err
	}
	spec := s.spec(app, d.ImageURI, keys, jobs)
	if err := stacktemplate.Validate(spec); err != nil {
		return s.fail(ctx, d, err.Error())
	}
	// A cancelled or failed attempt may still be tearing down or rolling
	// back; CloudFormation refuses a new operation until it is done.
	if st, err := s.aws.Stacks.Status(ctx, s.stackName(app)); err == nil && st.State == awsx.StackInProgress && (strings.HasPrefix(st.Raw, "DELETE_") || strings.Contains(st.Raw, "ROLLBACK")) {
		if d.StackEvent != waitingForCleanup {
			d.StackEvent = waitingForCleanup
			return s.store.UpdateDeployment(ctx, d)
		}
		return nil
	}
	if err := s.clearOrphanBucket(ctx, app); err != nil {
		return s.fail(ctx, d, err.Error())
	}
	tmpl, err := stacktemplate.Render(spec)
	if err != nil {
		return s.fail(ctx, d, "render template: "+err.Error())
	}
	changed, err := s.aws.Stacks.Deploy(ctx, s.stackName(app), tmpl, s.cfg.AppStackRoleArn, s.tags(app))
	if err != nil {
		return s.fail(ctx, d, "CloudFormation rejected the deployment: "+err.Error())
	}
	if !changed {
		// Same template as what is live (env-only change or a no-op redeploy).
		// ECS re-reads SSM only on new tasks, so force a fresh deployment.
		s.log.Info("stack unchanged; forcing ECS redeploy", "app", app.Name, "deployment", d.Number)
		return s.finishRollout(ctx, app, d, "Restarted with current configuration")
	}
	d.RolloutStatus = domain.PhaseRunning
	d.StackEvent = "Rolling out"
	return s.store.UpdateDeployment(ctx, d)
}

func (s *Service) pollRollout(ctx context.Context, app domain.App, d domain.Deployment) error {
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil {
		return err
	}
	switch st.State {
	case awsx.StackInProgress:
		if strings.HasPrefix(st.Raw, "DELETE_") {
			// First creation failed and CloudFormation is removing the stack.
			reason := st.Reason
			if reason == "" {
				reason = "the service never became healthy"
			}
			return s.fail(ctx, d, withHealth(humanFailure(reason), d.StackEvent))
		}
		// CloudFormation occasionally stalls an operation with nothing to
		// show for it. A first creation past the limit is cancelled by
		// deleting the half-made stack (nothing is serving yet); an update
		// is left to CloudFormation, which finishes or rolls back on its own
		// while the previous version keeps serving, and the deployment is
		// marked failed so nobody waits on it.
		// What the load balancer sees at the health path, once the service
		// has had a minute: "answered 404" beats "Updating service".
		var health string
		if time.Since(d.StartedAt) > time.Minute {
			health = s.healthDetail(ctx, app)
		}
		if time.Since(d.StartedAt) > rolloutTimeout && health != "" {
			// Not a stall: the app is being replaced over and over because
			// it never passes its health check. Say so and stop waiting.
			if strings.HasPrefix(st.Raw, "CREATE_") {
				if err := s.aws.Stacks.Delete(ctx, s.stackName(app)); err != nil {
					s.log.Warn("cancel unhealthy creation", "app", app.Name, "err", err)
				}
				return s.fail(ctx, d, "The app never became healthy, so its creation was cancelled: "+health)
			}
			return s.fail(ctx, d, fmt.Sprintf("The new version has not become healthy after %d minutes: %s The previous version keeps serving; CloudFormation will roll back on its own.", int(rolloutTimeout.Minutes()), health))
		}
		if time.Since(d.StartedAt) > rolloutTimeout {
			if strings.HasPrefix(st.Raw, "CREATE_") {
				if err := s.aws.Stacks.Delete(ctx, s.stackName(app)); err != nil {
					s.log.Warn("cancel stalled creation", "app", app.Name, "err", err)
				}
				s.audit(ctx, domain.User{}, "deploy.stalled", &app, map[string]any{"number": d.Number, "minutes": int(rolloutTimeout.Minutes())})
				reason := fmt.Sprintf("Creating the app's stack was still not finished after %d minutes, so it was cancelled. This is a CloudFormation stall, not a problem with the app.", int(rolloutTimeout.Minutes()))
				if d.CommitMessage != stallRetryMessage {
					// One automatic retry with the same image, once the delete
					// has gone through; a second stall is left for a person.
					s.retryAfterStall(app, d)
					return s.fail(ctx, d, reason+" It is being retried automatically.")
				}
				return s.fail(ctx, d, reason+" The retry stalled too; deploy again, and if it keeps happening an admin should raise it with AWS support.")
			}
			return s.fail(ctx, d, fmt.Sprintf("The rollout was still not finished after %d minutes. The previous version keeps serving; CloudFormation will finish or roll back on its own. Deploy again once the stack settles.", int(rolloutTimeout.Minutes())))
		}
		event := humanStackStatus(st.Raw)
		if health != "" {
			event += healthSep + health
		}
		if st.Raw != "" && d.StackEvent != event {
			d.StackEvent = event
			return s.store.UpdateDeployment(ctx, d)
		}
		return nil
	case awsx.StackComplete:
		return s.finishRollout(ctx, app, d, "Live")
	case awsx.StackMissing:
		// A first creation that failed is deleted by CloudFormation, often
		// between two polls; the deleted stack still has the reason.
		reason := s.aws.Stacks.LastFailure(ctx, s.stackName(app))
		if reason == "" {
			reason = "the stack was deleted during rollout"
		}
		return s.fail(ctx, d, humanFailure(reason))
	default:
		reason := st.Reason
		if reason == "" {
			reason = st.Raw
		}
		return s.fail(ctx, d, withHealth(humanFailure(reason), d.StackEvent))
	}
}

// waitingForCleanup is the event while a previous attempt's stack operation finishes.
const waitingForCleanup = "Waiting for the previous attempt to finish cleaning up"

// healthSep joins the stack status and the health detail in StackEvent.
const healthSep = ". Waiting for the app to become healthy: "

// healthDetail says, in words, what the load balancer sees at the app's
// health path right now; "" when it sees a healthy target, nothing yet, or
// the app has no address.
func (s *Service) healthDetail(ctx context.Context, app domain.App) string {
	if app.Kind == domain.AppKindJob || s.aws.Targets == nil {
		return ""
	}
	tg, err := s.aws.Stacks.ResourceID(ctx, s.stackName(app), "TargetGroup")
	if err != nil || tg == "" {
		return ""
	}
	th, err := s.aws.Targets.Health(ctx, tg)
	if err != nil {
		return ""
	}
	return humanHealth(th, app.HealthPath, app.Port)
}

var healthCodeRe = regexp.MustCompile(`\[(\d{3})`)

// humanHealth turns a target-health reason into what to do about it.
func humanHealth(th awsx.TargetHealth, path string, port int) string {
	if th.Healthy > 0 || th.Unhealthy == 0 {
		return ""
	}
	code := ""
	if m := healthCodeRe.FindStringSubmatch(th.Description); m != nil {
		code = m[1]
	}
	switch {
	case th.Reason == "Target.ResponseCodeMismatch" && code == "404":
		return fmt.Sprintf("the health check at %s answered 404 (not found), so the app does not serve that path. Add the route, or change the health check path under Settings → General.", path)
	case th.Reason == "Target.ResponseCodeMismatch" && strings.HasPrefix(code, "5"):
		return fmt.Sprintf("the health check at %s answered %s, so the app is failing on that path; the Logs tab has the error.", path, code)
	case th.Reason == "Target.ResponseCodeMismatch" && code != "":
		return fmt.Sprintf("the health check at %s answered %s; it must answer 200 without redirecting or asking for sign-in.", path, code)
	case th.Reason == "Target.Timeout":
		return fmt.Sprintf("the health check at %s did not answer in time, so the app may still be starting, or is not listening on port %d.", path, port)
	case th.Reason == "Target.FailedHealthChecks":
		return fmt.Sprintf("the app is not answering on port %d at %s.", port, path)
	}
	if th.Description != "" {
		return th.Description + "."
	}
	return "the health check is failing."
}

// withHealth carries the last health detail seen during the rollout onto
// the failure reason, so "rolled back" says why.
func withHealth(reason, lastEvent string) string {
	if i := strings.Index(lastEvent, healthSep); i >= 0 {
		return reason + " Last seen: " + lastEvent[i+len(healthSep):]
	}
	return reason
}

func (s *Service) finishRollout(ctx context.Context, app domain.App, d domain.Deployment, event string) error {
	now := time.Now()
	d.RolloutStatus = domain.PhaseSucceeded
	d.StackEvent = event
	d.FinishedAt = &now
	if err := s.store.UpdateDeployment(ctx, d); err != nil {
		return err
	}
	if err := s.store.SupersedeOthers(ctx, app.ID, d.ID); err != nil {
		return err
	}
	if app.Status == domain.AppStatusNew {
		_ = s.store.SetAppStatus(ctx, app.ID, domain.AppStatusActive)
	}
	s.log.Info("deployment live", "app", app.Name, "deployment", d.Number, "url", s.AppURL(app))
	s.notifyDeployment(ctx, app, d, notify.EventLive, "")
	s.startPending(ctx, app.ID)
	return nil
}

// retryAfterStall queues one more deployment with the same image once the
// cancelled stack is gone. Runs in the background: a delete takes a minute
// and the worker must not block on it.
func (s *Service) retryAfterStall(app domain.App, d domain.Deployment) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		t := time.NewTicker(stallPollInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				s.log.Warn("stalled-creation retry: stack never finished deleting", "app", app.Name)
				return
			case <-t.C:
				st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
				if err != nil || st.State != awsx.StackMissing {
					continue
				}
				if _, err := s.Trigger(ctx, app, domain.TriggerManual, "platform", d.CommitSHA, stallRetryMessage, d.ImageURI); err != nil {
					s.log.Warn("stalled-creation retry could not be queued", "app", app.Name, "err", err)
				}
				return
			}
		}
	}()
}

// clearOrphanBucket handles a bucket that exists before the app's stack
// does. A first creation that failed part-way (the bucket is made, then a
// later call on it is refused) leaves the bucket behind, and CloudFormation
// then refuses to create "a resource that already exists" forever. An empty
// leftover is removed; one with files in it (a kept-forever bucket from an
// earlier app of the same name) is not touched.
func (s *Service) clearOrphanBucket(ctx context.Context, app domain.App) error {
	if !app.HasStorage || s.aws.Buckets == nil {
		return nil
	}
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil || st.State != awsx.StackMissing {
		return err
	}
	bucket := stacktemplate.BucketName(s.cfg.PlatformName, app.Name, s.cfg.AWSAccountID)
	exists, empty, err := s.aws.Buckets.Empty(ctx, bucket)
	if err != nil {
		return fmt.Errorf("check storage bucket: %w", err)
	}
	if !exists {
		return nil
	}
	if !empty {
		return fmt.Errorf("a storage bucket named %s already exists and has files in it (kept from an earlier app with this name), so the app's stack cannot be created. An admin can empty or remove that bucket, or the app can use a different name", bucket)
	}
	if err := s.aws.Buckets.EmptyAndDelete(ctx, bucket); err != nil {
		return fmt.Errorf("remove leftover storage bucket: %w", err)
	}
	s.log.Info("removed empty leftover bucket before stack creation", "app", app.Name, "bucket", bucket)
	s.audit(ctx, domain.User{}, "storage.orphan_removed", &app, map[string]any{"bucket": bucket})
	return nil
}

// --- delete ------------------------------------------------------------------

func (s *Service) finishDelete(ctx context.Context, app domain.App) error {
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil {
		return err
	}
	switch st.State {
	case awsx.StackInProgress:
		return nil
	case awsx.StackFailed:
		// DELETE_FAILED: retry; CloudFormation usually clears it.
		s.log.Warn("stack delete failed, retrying", "app", app.Name, "reason", st.Reason)
		return s.aws.Stacks.Delete(ctx, s.stackName(app))
	case awsx.StackComplete:
		return s.aws.Stacks.Delete(ctx, s.stackName(app))
	}
	// Stack is gone; remove everything the stack did not own.
	if err := s.aws.Images.DeleteRepo(ctx, s.imageRepo(app)); err != nil {
		return fmt.Errorf("delete image repo: %w", err)
	}
	if err := s.aws.SSM.DeleteByPrefix(ctx, s.paramPrefix(app)); err != nil {
		return fmt.Errorf("delete parameters: %w", err)
	}
	// Every app has a callback registered at creation, so remove it on delete
	// regardless of whether the gate was ever turned on.
	if err := s.syncAuthClient(ctx); err != nil {
		s.log.Warn("resync dex callbacks after delete", "app", app.Name, "err", err)
	}
	if app.HasStorage && s.aws.Buckets != nil {
		bucket := stacktemplate.BucketName(s.cfg.PlatformName, app.Name, s.cfg.AWSAccountID)
		if app.StorageRetentionDays == 0 {
			s.log.Info("bucket kept: app chose keep-forever", "app", app.Name, "bucket", bucket)
			_ = s.store.Audit(ctx, domain.AuditEvent{ActorEmail: "platform", Action: "storage.retained", AppName: app.Name, Detail: map[string]any{"bucket": bucket}})
		} else if err := s.aws.Buckets.EmptyAndDelete(ctx, bucket); err != nil {
			return fmt.Errorf("delete bucket: %w", err)
		}
	}
	if app.HasDatabase && s.db != nil {
		if err := s.db.Drop(ctx, app.Name); err != nil {
			return fmt.Errorf("drop database: %w", err)
		}
	}
	if err := s.store.DeleteApp(ctx, app.ID); err != nil {
		return err
	}
	s.log.Info("app deleted", "app", app.Name)
	return s.store.Audit(ctx, domain.AuditEvent{ActorEmail: "platform", Action: "app.deleted", AppName: app.Name})
}

// --- wording -----------------------------------------------------------------

func humanStackStatus(raw string) string {
	switch raw {
	case "CREATE_IN_PROGRESS":
		return "Creating service"
	case "UPDATE_IN_PROGRESS":
		return "Updating service"
	case "UPDATE_COMPLETE_CLEANUP_IN_PROGRESS":
		return "Cleaning up"
	case "ROLLBACK_IN_PROGRESS", "UPDATE_ROLLBACK_IN_PROGRESS":
		return "Rolling back"
	}
	return raw
}

func humanFailure(reason string) string {
	switch {
	case strings.Contains(strings.ToLower(reason), "circuit breaker"), strings.Contains(reason, "CircuitBreaker"):
		return "The new version never became healthy (health checks failed), so it was rolled back. Check the app listens on $PORT and answers the health path."
	case strings.Contains(reason, "Priority"):
		return "Listener rule priority conflict: " + reason
	case strings.Contains(reason, "not authorized to perform"):
		return "The platform's stack role is missing a permission; an admin needs to fix the platform, not the app: " + reason
	case strings.Contains(reason, "Validation failed"):
		return "CloudFormation rejected the app's stack before creating anything (usually a resource that already exists). " + reason
	}
	return reason
}
