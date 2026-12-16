package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/detect"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/notify"
	"airstrip/api/internal/scan"
	"airstrip/api/internal/stacktemplate"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
	"crypto/sha256"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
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
	telemetry.RecordDeploymentsActive(ctx, len(deps))
	for _, d := range deps {
		if ctx.Err() != nil {
			return
		}
		if err := s.tracedStep(ctx, d); err != nil && !errors.Is(err, ErrBusy) {
			s.log.Error("deployment step failed", "deployment", d.ID, "err", err)
		}
	}
	s.reconcileSettings(ctx)
	deleting, err := s.store.ListAppsByStatus(ctx, domain.AppStatusDeleting)
	if err != nil {
		s.log.Error("list deleting apps", "err", err)
		return
	}
	for _, app := range deleting {
		if err := s.withAppLock(ctx, app.ID, func(work context.Context) error { return s.finishDelete(work, app) }); err != nil {
			s.log.Error("app deletion step failed", "app", app.Name, "err", err)
		}
	}
}

// tracedStep wraps step in a deploy.step span. Each tick is its own trace;
// every step of one deployment links to the same deployment span context
// (its id derived from the deployment id), so a backend can list a
// deployment's steps end to end without the control plane storing a trace id.
func (s *Service) tracedStep(ctx context.Context, d domain.Deployment) (err error) {
	phase := stepPhase(d)
	ctx, span := telemetry.Tracer().Start(ctx, "deploy.step",
		trace.WithAttributes(
			attribute.String("app.id", d.AppID),
			attribute.String("deployment.id", d.ID),
			attribute.Int("deployment.number", d.Number),
			attribute.String("deploy.phase", phase),
		),
		trace.WithLinks(trace.Link{SpanContext: deploymentSpanContext(d), Attributes: []attribute.KeyValue{attribute.String("deployment.id", d.ID)}}),
	)
	start := time.Now()
	defer func() {
		telemetry.RecordDeployStep(ctx, phase, time.Since(start), err)
		telemetry.End(span, err)
	}()
	if app, err := s.store.GetAppByID(ctx, d.AppID); err == nil {
		span.SetAttributes(attribute.String("app.slug", app.Slug), attribute.String("workspace.id", app.WorkspaceID))
	}
	err = s.withAppLock(ctx, d.AppID, func(work context.Context) error {
		fresh, e := s.store.GetDeploymentByID(work, d.ID)
		if e != nil {
			return e
		}
		if !fresh.InProgress() {
			return nil
		}
		return s.step(work, fresh)
	})
	if d2, e := s.store.GetDeploymentByID(ctx, d.ID); e == nil {
		span.SetAttributes(attribute.String("deploy.outcome", string(d2.BuildStatus)+"/"+string(d2.RolloutStatus)))
	}
	return err
}

// stepPhase names the transition step is about to attempt.
func stepPhase(d domain.Deployment) string {
	switch {
	case d.BuildStatus == domain.PhasePending:
		return "build.start"
	case d.BuildStatus == domain.PhaseRunning:
		return "build.poll"
	case d.RolloutStatus == domain.PhasePending:
		return "rollout.start"
	case d.RolloutStatus == domain.PhaseRunning:
		return "rollout.poll"
	}
	return "unexpected"
}

// deploymentSpanContext is a stable, never-exported span context derived
// from the deployment id (16 random bytes, which is exactly a trace id).
func deploymentSpanContext(d domain.Deployment) trace.SpanContext {
	sum := sha256.Sum256([]byte("deployment:" + d.ID))
	var tid trace.TraceID
	var sid trace.SpanID
	copy(tid[:], sum[:16])
	copy(sid[:], sum[16:24])
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid})
}

// step advances one deployment by at most one state transition.
func (s *Service) step(ctx context.Context, d domain.Deployment) error {
	app, err := s.store.GetAppByID(ctx, d.AppID)
	if errors.Is(err, store.ErrNotFound) {
		d.PublicationPhase = "recovered" // deletion supersedes restoring serving resources
		return s.fail(ctx, d, "app no longer exists")
	}
	if err != nil {
		return err
	}
	if app.Status == domain.AppStatusDeleting {
		d.PublicationPhase = "recovered"
		return s.fail(ctx, d, "app is being deleted")
	}
	if d.PublicationPhase == "recovering" {
		return s.recoverGeneration(ctx, app, d)
	}
	if d.BuildStatus == domain.PhasePending || d.RolloutStatus == domain.PhasePending && d.BuildStatus != domain.PhaseRunning {
		if err := s.billingCheck(ctx, app.WorkspaceID); err != nil {
			return s.fail(ctx, d, err.Error())
		}
	}
	switch {
	case d.BuildStatus == domain.PhasePending:
		// The repo's settings file owns whatever it mentions, on every build,
		// and the runtime is re-checked against the commit being built.
		if updated, note, err := s.applyRepoConfig(ctx, app, d); err != nil {
			s.log.Warn(s.cfg.RepoConfigFile()+" not applied", "app", app.Name, "err", err)
		} else {
			app = updated
			if note != "" && d.Output != note {
				d.Output = note
				if err := s.store.UpdateDeployment(ctx, d); err != nil {
					return err
				}
			}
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
	if d.GenerationPlanned && d.PublicationPhase != "recovered" && (d.PublicationPhase != "" || d.RolloutDriver == "ecs" && d.PreviousTaskDefinition != "") {
		d.PublicationPhase = "recovering"
		d.PublicationError = reason
		d.RolloutStatus = domain.PhaseRunning
		d.StackEvent = "Restoring the previous release"
		return s.store.UpdateDeployment(ctx, d)
	}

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
	s.log.Warn("deployment failed", "deployment", d.ID, "reason", reason, "secondsSinceQueued", int(now.Sub(d.StartedAt).Seconds()))
	if app, err := s.store.GetAppByID(ctx, d.AppID); err == nil {
		telemetry.RecordDeployment(ctx, string(app.Runtime.OrDefault()), string(d.Trigger), "failed", now.Sub(d.StartedAt))
	}
	telemetry.SetAttributes(ctx, attribute.Int("deployment.seconds_since_queued", int(now.Sub(d.StartedAt).Seconds())), attribute.String("deployment.outcome", "failed"))
	_ = s.aws.SSM.Delete(ctx, s.tokenParam(d))
	_ = s.aws.SSM.DeleteByPrefix(ctx, s.tokenParam(d)+"-vars")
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
	if s.pushBlocked(ctx, app, sha, msg) {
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
	if d.BuildApp != nil {
		app = *d.BuildApp
	}
	if d.BuildKey == "" {
		key, err := s.buildKey(ctx, app, d.CommitSHA)
		if err != nil {
			return err
		}
		d.BuildKey, d.Runtime, d.BuildApp = key, app.Runtime.OrDefault(), &app
		d.ConfigHash, err = s.configHashWithBuild(ctx, app, key)
		if err != nil {
			return err
		}
		if err := s.store.UpdateDeployment(ctx, d); err != nil {
			return err
		}
	}
	// App image tags are immutable and named after the commit. If this
	// commit was already built and pushed (a retry after a failed rollout,
	// "Deploy now" on the current head), a rebuild would only fail at the
	// push, so reuse the image and go straight to the rollout. An image in
	// the registry passed the scan when it was built. A static or
	// serverless build is the same: its files are in the sites bucket.
	if app.Runtime.OrDefault() == domain.RuntimeContainer {
		if digest, err := s.aws.Images.Digest(ctx, s.imageRepo(app), buildTag(d)); err == nil && digest != "" {
			t := true
			d.ScanPassed = &t
			d.ImageURI = digest
			d.BuildStatus = domain.PhaseSkipped
			d.StackEvent = "Reused the image already built for this commit"
			s.log.Info("build skipped: image exists for commit", "app", app.Name, "deployment", d.Number, "image", digest)
			return s.store.UpdateDeployment(ctx, d)
		}
	} else if s.artifactExists(ctx, app, buildTag(d)) {
		t := true
		d.ScanPassed = &t
		d.Artifact = s.artifactPrefix(app, buildTag(d))
		d.BuildStatus = domain.PhaseSkipped
		d.StackEvent = "Reused the files already built for this commit"
		s.log.Info("build skipped: files exist for commit", "app", app.Name, "deployment", d.Number, "artifact", d.Artifact)
		return s.store.UpdateDeployment(ctx, d)
	}
	if app.Runtime.OrDefault() != domain.RuntimeContainer && !s.edgeReady() {
		return s.fail(ctx, d, ErrEdgeUnavailable.Error())
	}
	if app.Runtime.OrDefault() == domain.RuntimeContainer {
		// An app that started as a static site or serverless has no
		// image repository yet; the build pushes to it.
		if _, err := s.aws.Images.EnsureRepo(ctx, s.imageRepo(app), s.tags(app)); err != nil {
			return s.fail(ctx, d, "could not create the app's image repository: "+err.Error())
		}
	}
	env := d.BuildEnvironment
	if env == nil {
		vars, err := s.store.ListEnvVars(ctx, app.ID)
		if err != nil {
			return err
		}
		if err := s.reserveClaims(ctx, app, []domain.ResourceClaim{s.claim(app, d, "build-parameters", s.tokenParam(d), map[string]int64{"ssm_parameters": int64(len(vars) + 1)})}); err != nil {
			return s.fail(ctx, d, err.Error())
		}
		token, err := s.gh.FreshInstallationToken(ctx, app.InstallationID)
		if err != nil {
			return s.fail(ctx, d, "could not get a GitHub token: "+err.Error())
		}
		if err := s.aws.SSM.PutSecure(ctx, s.tokenParam(d), token, s.tags(app)); err != nil {
			return s.fail(ctx, d, "could not stage the build token: "+err.Error())
		}

		buildVars := map[string]string{}
		for _, v := range vars {
			value, err := s.aws.SSM.GetSecure(ctx, s.paramPrefix(app)+"/"+v.Key)
			if err != nil {
				return err
			}
			param := s.tokenParam(d) + "-vars/" + v.Key
			if err := s.aws.SSM.PutSecure(ctx, param, value, s.tags(app)); err != nil {
				return err
			}
			buildVars["BUILD_VAR_"+v.Key] = param
		}
		env = map[string]string{
			"BUILD_IDENTITY": d.ID, "BUILD_KEY": d.BuildKey,
			"REPO_FULL_NAME": app.RepoFullName,
			"COMMIT_SHA":     d.CommitSHA,
			"ROOT_DIR":       app.RootDir,
			"BUILDER":        string(app.Builder),
			"BUILD_COMMAND":  app.BuildCommand,
			"START_COMMAND":  app.StartCommand,
			"IMAGE_REPO":     s.cfg.ECRRegistry + "/" + s.imageRepo(app),
			"APP_SLUG":       app.Slug,
			// The runtime decides the build path (docs/adr/0001): files for a
			// static site, the adapter's functions for serverless, an image
			// otherwise. Static and serverless builds land in the sites bucket.
			"OUTPUT_DIR":   app.OutputDir,
			"RUNTIME":      string(app.Runtime.OrDefault()),
			"STATIC_MODE":  app.StaticMode,
			"ADAPTER":      s.adapterFor(app),
			"SITES_BUCKET": s.cfg.CDNSitesBucket,
			"ARTIFACT_KEY": s.artifactPrefix(app, buildTag(d)),
		}
		for k, v := range buildVars {
			env[k] = v
		}
		for k, v := range detect.BuildEnv(detect.Builder(app.Builder), app.BuildCommand, app.OutputDir) {
			env[k] = v
		}
		// What this workspace does with each class of finding. An override on a
		// stopped deployment demotes its classes for this build alone.
		ws, err := s.store.GetWorkspace(ctx, app.WorkspaceID)
		if err != nil {
			return s.fail(ctx, d, "could not read the workspace's scan policy: "+err.Error())
		}
		policy := scanPolicy(ws, d)
		env["SCAN_VULNERABILITIES"] = string(policy[domain.ScanVulnerabilities])
		env["SCAN_SECRETS"] = string(policy[domain.ScanSecrets])

		d.BuildEnvironment = env
		if err := s.store.UpdateDeployment(ctx, d); err != nil {
			return err
		}
	}
	bctx, bspan := telemetry.Tracer().Start(ctx, "codebuild.StartBuild", trace.WithAttributes(
		attribute.String("app.slug", app.Slug), attribute.Int("deployment.number", d.Number), attribute.String("vcs.commit.sha", d.CommitSHA)))
	buildID, err := s.aws.Build.Start(bctx, s.cfg.CodeBuildProject, env, s.tokenParam(d))
	bspan.SetAttributes(attribute.String("codebuild.build_id", buildID))
	telemetry.End(bspan, err)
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

// scanPolicy is the workspace's policy for each class of finding, with any
// class the deployment overrides demoted to "warn" for this build alone.
func scanPolicy(ws domain.Workspace, d domain.Deployment) map[domain.ScanClass]domain.ScanPolicy {
	policy := map[domain.ScanClass]domain.ScanPolicy{
		domain.ScanVulnerabilities: ws.ScanPolicyFor(domain.ScanVulnerabilities),
		domain.ScanSecrets:         ws.ScanPolicyFor(domain.ScanSecrets),
	}
	for _, c := range d.ScanWarnOnly {
		policy[c] = domain.PolicyWarn
	}
	return policy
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
	if d.Runtime != "" {
		app.Runtime = d.Runtime
	}
	res, err := s.aws.Build.Get(ctx, d.BuildID)
	if err != nil {
		return err
	}
	if res.Status != awsx.BuildInProgress {
		if err := s.observeBuild(ctx, app, d, res); err != nil {
			return err
		}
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
			blocked := scan.BlockedClasses(findings, verdict)
			passed := verdict != nil && len(blocked) == 0
			d.ScanPassed = &passed
			switch {
			case len(blocked) > 0:
				// Secrets sort first, so when both classes stopped the build
				// the one named is the one an override has to lift first;
				// the rebuild then names the other, and each is a decision
				// of its own.
				d.ScanBlocked = blocked[0]
				reason = scan.Summary(findings, blocked)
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
	// Succeeded: resolve what the build produced. A container build pushed
	// an image under the commit tag; a static or serverless build uploaded
	// its files under the commit's prefix, with a manifest last.
	if app.Runtime.OrDefault() == domain.RuntimeContainer {
		digest, err := s.aws.Images.Digest(ctx, s.imageRepo(app), buildTag(d))
		if err != nil {
			return s.fail(ctx, d, "image was not found after the build: "+err.Error())
		}
		d.ImageURI = digest
	} else {
		if !s.artifactExists(ctx, app, buildTag(d)) {
			return s.fail(ctx, d, "the build finished but its files were not found in the sites bucket; the build log has the details")
		}
		d.Artifact = s.artifactPrefix(app, buildTag(d))
	}
	_ = s.aws.SSM.Delete(ctx, s.tokenParam(d))
	_ = s.aws.SSM.DeleteByPrefix(ctx, s.tokenParam(d)+"-vars")
	t := true
	d.ScanPassed = &t
	// A passing scan can still carry findings the workspace only warns
	// about; keep them on the record so they are visible on the deployment.
	if findings, verdict := s.readScan(ctx, res); verdict != nil && len(findings) > 0 {
		d.ScanFindings = findings
	}
	if out := s.readOutput(ctx, res); out != "" {
		d.Output = joinNote(d.Output, out)
	}
	// Where the time went, on the deployment, in the span and as metrics:
	// the number a Vercel user judges the product on is push-to-live, and
	// this is how it is verified.
	slices := buildSlices(res.Phases)
	d.Output = joinNote(d.Output, buildTiming(slices))
	rt := string(app.Runtime.OrDefault())
	for _, sl := range slices {
		telemetry.RecordBuildPhase(ctx, rt, sl.name, sl.seconds)
		telemetry.SetAttributes(ctx, attribute.Int("build.phase."+sl.name+".seconds", sl.seconds))
	}
	d.BuildStatus = domain.PhaseSucceeded
	d.StackEvent = "Built"
	s.log.Info("build succeeded", "app", app.Name, "deployment", d.Number, "image", d.ImageURI, "artifact", d.Artifact, "phases", phaseSummary(res.Phases), "secondsSinceQueued", int(time.Since(d.StartedAt).Seconds()))
	return s.store.UpdateDeployment(ctx, d)
}

// buildSlice is one of the four slices of a build's time as the deployment
// row, the span and the metric name it: the wait for a machine, the setup
// before the framework runs, the framework's build, and the scan and
// upload after it.
type buildSlice struct {
	name    string
	seconds int
}

// buildSlices folds CodeBuild's phases into the four slices, in the order
// they happen. Empty when CodeBuild reported no phases.
func buildSlices(phases []awsx.BuildPhase) []buildSlice {
	secs := map[string]int{}
	for _, p := range phases {
		secs[p.Name] += p.Seconds
	}
	out := []buildSlice{
		{"machine", secs["QUEUED"] + secs["PROVISIONING"]},
		{"setup", secs["DOWNLOAD_SOURCE"] + secs["INSTALL"] + secs["PRE_BUILD"]},
		{"build", secs["BUILD"]},
		{"after", secs["POST_BUILD"] + secs["UPLOAD_ARTIFACTS"] + secs["FINALIZING"]},
	}
	total := 0
	for _, s := range out {
		total += s.seconds
	}
	if total == 0 {
		return nil
	}
	return out
}

// buildTiming is the one-line account of the slices for the deployment row.
func buildTiming(slices []buildSlice) string {
	if len(slices) == 0 {
		return ""
	}
	by := map[string]int{}
	for _, s := range slices {
		by[s.name] = s.seconds
	}
	return fmt.Sprintf("build %d s · scan and upload %d s · setup %d s · waited %d s for a machine", by["build"], by["after"], by["setup"], by["machine"])
}

func phaseSummary(phases []awsx.BuildPhase) string {
	parts := make([]string, 0, len(phases))
	for _, p := range phases {
		if p.Seconds > 0 {
			parts = append(parts, fmt.Sprintf("%s=%ds", strings.ToLower(p.Name), p.Seconds))
		}
	}
	return strings.Join(parts, " ")
}

// readOutput pulls the build's one-line summary of what it produced
// (BUILD_OUTPUT {"line": "214 files · 3.1 MB"}) out of the log.
func (s *Service) readOutput(ctx context.Context, res awsx.BuildResult) string {
	if res.LogGroup == "" || res.LogStream == "" {
		return ""
	}
	lines, err := s.aws.Logs.Grep(ctx, res.LogGroup, res.LogStream, "BUILD_OUTPUT", 5)
	if err != nil {
		return ""
	}
	for _, l := range lines {
		msg := strings.TrimSpace(l.Message)
		i := strings.Index(msg, "BUILD_OUTPUT")
		if i < 0 {
			continue
		}
		var v struct {
			Line string `json:"line"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(msg[i+len("BUILD_OUTPUT"):])), &v); err == nil && v.Line != "" {
			return v.Line
		}
	}
	return ""
}

// joinNote appends a build summary to whatever note the deployment
// already carries (a runtime move), on one line.
func joinNote(existing, add string) string {
	if existing == "" {
		return add
	}
	if add == "" {
		return existing
	}
	return existing + " · " + add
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
		Generation:          app.ResourceGeneration,
		Jobs:                templateJobs(app, jobs),
		Headless:            app.Kind == domain.AppKindJob,
		Platform:            s.cfg.PlatformName,
		Stage:               s.cfg.Stage,
		AppSlug:             app.Slug,
		Hostname:            s.hostname(app),
		ImageURI:            imageURI,
		Port:                app.Port,
		HealthPath:          app.HealthPath,
		CPU:                 app.CPU,
		MemoryMB:            app.MemoryMB,
		Replicas:            app.Replicas,
		Tier:                string(app.Tier),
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
		RequireAuth:         app.RequireAuth && s.signInGatingOn(context.Background()),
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
const rdsBundleInImage = "/workspace/.platform/rds-global-bundle.pem"

func caBundlePath(app domain.App) string {
	if !app.HasDatabase || app.Builder == domain.BuilderDockerfile {
		return ""
	}
	return rdsBundleInImage
}

func (s *Service) startRollout(ctx context.Context, app domain.App, d domain.Deployment) error {
	var planErr error
	app, planErr = s.planGeneration(ctx, app, &d)
	if planErr != nil {
		return s.fail(ctx, d, planErr.Error())
	}
	if d.GenerationPlanned && !d.RolloutStartedAt.IsZero() && time.Since(d.RolloutStartedAt) > rolloutTimeout {
		return s.fail(ctx, d, "replacement resource preparation timed out")
	}
	if err := s.admitGeneration(ctx, app, d); err != nil {
		return s.fail(ctx, d, err.Error())
	}
	if ready, err := s.prepareRoot(ctx, app, &d); err != nil {
		return err
	} else if !ready {
		return nil
	}

	if app.Runtime.HasServer() {
		if err := s.snapshotRuntimeConfig(ctx, app, &d); err != nil {
			return err
		}
	}
	if d.RolloutApp != nil {
		app = *d.RolloutApp
	} else {
		build := d.BuildKey
		if d.Trigger == domain.TriggerRollback {
			build = ""
		}
		hash, err := s.configHashWithBuild(ctx, app, build)
		if err != nil {
			return err
		}
		d.ConfigHash, d.RolloutApp = hash, &app
		if err := s.store.UpdateDeployment(ctx, d); err != nil {
			return err
		}
	}
	if d.BuildStatus == domain.PhaseSkipped {
		ev := notify.EventStarted
		if d.Trigger == domain.TriggerRollback {
			ev = notify.EventRolledBack
		}
		s.notifyDeployment(ctx, app, d, ev, "")
	}
	switch app.Runtime.OrDefault() {
	case domain.RuntimeStatic:
		return s.rolloutStatic(ctx, app, d)
	case domain.RuntimeServerless:
		return s.rolloutServerless(ctx, app, d)
	}
	if d.ImageURI == "" {
		return s.fail(ctx, d, "no image to deploy")
	}
	keys, err := s.envKeys(ctx, app)
	if err != nil {
		return err
	}
	jobs, err := s.store.ListCronJobs(ctx, app.ID)
	if err != nil {
		return err
	}
	if d.GenerationPlanned {
		jobs = d.RolloutJobs
	}
	spec := s.spec(app, d.ImageURI, keys, jobs)
	if d.RuntimeConfigPrefix != "" {
		spec.RuntimeParamPrefix = d.RuntimeConfigPrefix
		spec.SecretKeys = d.RuntimeKeys
	}
	if s.ExtraHosts != nil && !spec.Headless {
		hosts, err := s.ExtraHosts(ctx, app.ID)
		if err != nil {
			return err
		}
		spec.ExtraHosts = hosts
	}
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
	return s.rolloutContainer(ctx, app, d, spec)
}

func (s *Service) pollRollout(ctx context.Context, app domain.App, d domain.Deployment) error {
	if d.RolloutApp != nil {
		app = *d.RolloutApp
	}
	if d.RolloutDriver == "ecs" || d.RolloutDriver == "ecs-cancel" {
		return s.pollService(ctx, app, d)
	}
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil {
		return err
	}
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		return s.pollServerlessStack(ctx, app, d, st)
	}
	switch st.State {
	case awsx.StackInProgress:
		if strings.HasPrefix(st.Raw, "DELETE_") {
			// First creation failed and CloudFormation is removing the stack.
			reason := st.Reason
			if reason == "" {
				reason = "the service never became healthy"
			}
			return s.fail(ctx, d, withHealth(humanFailure(reason, s.cfg.ProductName), d.StackEvent))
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
				return s.fail(ctx, d, reason+" The retry stalled too; deploy again, and if it keeps happening the "+s.cfg.ProductName+" team should raise it with AWS support.")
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
		if d.GenerationPlanned && d.NewGeneration && d.TaskDefinition == "" {
			outputs, err := s.aws.Stacks.Outputs(ctx, s.stackName(app))
			if err != nil {
				return err
			}
			d.TaskDefinition = outputs["TaskDefinitionArn"]
			if d.TaskDefinition == "" {
				return fmt.Errorf("candidate task definition unavailable")
			}
			if err := s.store.UpdateDeployment(ctx, d); err != nil {
				return err
			}
		}
		if s.aws.Services != nil && app.Kind != domain.AppKindJob {
			// The stack is settled; what matters now is the service's
			// newest deployment (a direct rollout, or the tail of a
			// CloudFormation one).
			return s.pollService(ctx, app, d)
		}
		return s.finishRollout(ctx, app, d, "Live")
	case awsx.StackMissing:
		// A first creation that failed is deleted by CloudFormation, often
		// between two polls; the deleted stack still has the reason.
		reason := s.aws.Stacks.LastFailure(ctx, s.stackName(app))
		if reason == "" {
			reason = "the stack was deleted during rollout"
		}
		return s.fail(ctx, d, humanFailure(reason, s.cfg.ProductName))
	default:
		reason := st.Reason
		if reason == "" {
			reason = st.Raw
		}
		return s.fail(ctx, d, withHealth(humanFailure(reason, s.cfg.ProductName), d.StackEvent))
	}
}

// pollServerlessStack follows a serverless app's stack operation; once it
// is complete the functions are running this build and the edge is told.
func (s *Service) pollServerlessStack(ctx context.Context, app domain.App, d domain.Deployment, st awsx.StackStatus) error {
	switch st.State {
	case awsx.StackInProgress:
		if strings.HasPrefix(st.Raw, "DELETE_") {
			reason := st.Reason
			if reason == "" {
				reason = "the functions could not be created"
			}
			return s.fail(ctx, d, humanFailure(reason, s.cfg.ProductName))
		}
		if time.Since(d.StartedAt) > rolloutTimeout {
			return s.fail(ctx, d, fmt.Sprintf("Setting up the functions was still not finished after %d minutes. CloudFormation will finish or roll back on its own; deploy again once it settles.", int(rolloutTimeout.Minutes())))
		}
		event := eventCreatingFns
		if strings.HasPrefix(st.Raw, "UPDATE_") {
			event = eventUpdatingFns
		}
		if strings.Contains(st.Raw, "ROLLBACK") {
			event = "Rolling back"
		}
		if d.StackEvent != event {
			d.StackEvent = event
			return s.store.UpdateDeployment(ctx, d)
		}
		return nil
	case awsx.StackComplete:
		if d.StackShape != "" && !d.GenerationPlanned {
			if err := s.store.SetAppShapeHash(ctx, app.ID, d.StackShape); err != nil {
				return err
			}
		}
		return s.finishServerless(ctx, app, d, false)
	case awsx.StackMissing:
		reason := s.aws.Stacks.LastFailure(ctx, s.stackName(app))
		if reason == "" {
			reason = "the stack was deleted during rollout"
		}
		return s.fail(ctx, d, humanFailure(reason, s.cfg.ProductName))
	default:
		reason := st.Reason
		if reason == "" {
			reason = st.Raw
		}
		return s.fail(ctx, d, humanFailure(reason, s.cfg.ProductName))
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
	if ready, err := s.publishGeneration(ctx, app, &d); err != nil {
		return s.fail(ctx, d, err.Error())
	} else if !ready {
		return nil
	}

	if app.Runtime.OrDefault() == domain.RuntimeContainer && app.Kind != domain.AppKindJob {
		// The service is live behind the load balancer; now the address
		// may follow (an app that just became a container). Static and
		// serverless rollouts synced their tenant before publishing.
		if err := s.SyncTenant(ctx, app); err != nil {
			s.log.Warn("sync tenant after rollout", "app", app.Name, "err", err)
			return s.fail(ctx, d, "publish the app address: "+err.Error())
		}
	}
	now := time.Now()
	if d.GenerationPlanned {
		d.PublicationPhase = "committed"
	}
	d.RolloutStatus = domain.PhaseSucceeded
	d.StackEvent = event
	d.FinishedAt = &now
	if finisher, ok := s.store.(interface {
		CompleteDeployment(context.Context, domain.Deployment) error
	}); ok {
		if err := finisher.CompleteDeployment(ctx, d); err != nil {
			return err
		}
	} else {
		if d.StackShape != "" {
			if err := s.store.SetAppShapeHash(ctx, app.ID, d.StackShape); err != nil {
				return err
			}
		}
		if err := s.store.UpdateDeployment(ctx, d); err != nil {
			return err
		}
		if err := s.store.SupersedeOthers(ctx, app.ID, d.ID); err != nil {
			return err
		}
		if app.Status == domain.AppStatusNew {
			if err := s.store.SetAppStatus(ctx, app.ID, domain.AppStatusActive); err != nil {
				return err
			}
		}
	}
	if app.HasDatabase && s.db != nil {
		if err := s.db.EnsureLimits(ctx, app.Slug, app.Tier); err != nil {
			s.log.Warn("apply live database limits", "app", app.ID, "err", err)
		}
	}
	s.log.Info("deployment live", "app", app.Name, "deployment", d.Number, "url", s.AppURL(app), "runtime", string(app.Runtime.OrDefault()), "secondsSinceQueued", int(now.Sub(d.StartedAt).Seconds()))
	telemetry.RecordDeployment(ctx, string(app.Runtime.OrDefault()), string(d.Trigger), "live", now.Sub(d.StartedAt))
	telemetry.SetAttributes(ctx, attribute.Int("deployment.seconds_since_queued", int(now.Sub(d.StartedAt).Seconds())), attribute.String("deployment.outcome", "live"))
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
	bucket := stacktemplate.BucketName(s.cfg.PlatformName, app.Slug, s.cfg.AWSAccountID)
	exists, empty, err := s.aws.Buckets.Empty(ctx, bucket)
	if err != nil {
		return fmt.Errorf("check storage bucket: %w", err)
	}
	if !exists {
		return nil
	}
	if !empty {
		return fmt.Errorf("a storage bucket named %s already exists and has files in it (kept from an earlier app with this name), so the app's stack cannot be created. Create the app under a different name, which gives it a bucket of its own", bucket)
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
	if claims, ok := s.store.(generationStore); ok {
		owned, err := claims.ResourceClaims(ctx, app.ID)
		if err != nil {
			return err
		}
		if len(owned) > 0 {
			var failures []error
			for _, c := range owned {
				if err := s.reconcileClaim(ctx, claims, c, owned); err != nil {
					failures = append(failures, err)
				}
			}
			return errors.Join(failures...)
		}
	}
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
	// Stack is gone; remove everything the stack did not own. The image
	// repository may exist whatever the app runs as now (it was a
	// container once); a missing one is not an error.
	if err := s.aws.Images.DeleteRepo(ctx, s.imageRepo(app)); err != nil {
		return fmt.Errorf("delete image repo: %w", err)
	}
	if s.RemoveDomainTenants != nil {
		if err := s.RemoveDomainTenants(ctx, app.ID); err != nil {
			return fmt.Errorf("remove the app's custom domains from the edge: %w", err)
		}
	}
	if err := s.removeEdge(ctx, app); err != nil {
		return err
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
		bucket := stacktemplate.BucketName(s.cfg.PlatformName, app.Slug, s.cfg.AWSAccountID)
		if app.StorageRetentionDays == 0 {
			s.log.Info("bucket kept: app chose keep-forever", "app", app.Name, "bucket", bucket)
			_ = s.store.Audit(ctx, domain.AuditEvent{WorkspaceID: app.WorkspaceID, ActorEmail: "platform", Action: "storage.retained", AppName: app.Name, Detail: map[string]any{"bucket": bucket}})
		} else if err := s.aws.Buckets.EmptyAndDelete(ctx, bucket); err != nil {
			return fmt.Errorf("delete bucket: %w", err)
		}
	}
	if app.HasDatabase && s.db != nil {
		if err := s.db.Drop(ctx, app.Slug); err != nil {
			return fmt.Errorf("drop database: %w", err)
		}
	}
	if err := s.store.DeleteApp(ctx, app.ID); err != nil {
		return err
	}
	s.log.Info("app deleted", "app", app.Name, "slug", app.Slug)
	return s.store.Audit(ctx, domain.AuditEvent{WorkspaceID: app.WorkspaceID, ActorEmail: "platform", Action: "app.deleted", AppName: app.Name, Detail: map[string]any{"slug": app.Slug}})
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

func humanFailure(reason, team string) string {
	switch {
	case strings.Contains(strings.ToLower(reason), "circuit breaker"), strings.Contains(reason, "CircuitBreaker"):
		return "The new version never became healthy (health checks failed), so it was rolled back. Check the app listens on $PORT and answers the health path."
	case strings.Contains(reason, "Priority"):
		return "Listener rule priority conflict: " + reason
	case strings.Contains(reason, "not authorized to perform"):
		return "The platform's stack role is missing a permission; the " + team + " team needs to fix the platform, not the app: " + reason
	case strings.Contains(reason, "Validation failed"):
		return "CloudFormation rejected the app's stack before creating anything (usually a resource that already exists). " + reason
	}
	return reason
}

func buildTag(d domain.Deployment) string {
	if d.BuildKey != "" {
		return d.BuildKey
	}
	return d.CommitSHA
}
