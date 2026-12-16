package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/stacktemplate"
)

// The rollout per runtime (docs/adr/0001 sections 2 and 4):
//
//   - static: write the edge entry. Done.
//   - serverless: make sure the stack has the right shape (CloudFormation
//     only when the shape changed), then swap the function code directly,
//     seed the ISR tags, and write the edge entry.
//   - container: same rule: CloudFormation only when the shape changed;
//     an image-only change registers a task definition and updates the
//     service directly. The app record is the source of truth for the
//     shape, and the stack is re-rendered from it whenever it changes, so
//     the two cannot drift apart for long.

// Events on the deployment while a rollout is in flight.
const (
	eventPublishing       = "Publishing"
	eventUpdatingCode     = "Updating the functions"
	eventCreatingFns      = "Creating the functions"
	eventUpdatingFns      = "Updating the functions' setup"
	eventRollingOut       = "Rolling out"
	eventRestarting       = "Restarting with the current configuration"
	eventRestartedCurrent = "Restarted with current configuration"
)

// --- static -------------------------------------------------------------------

func (s *Service) rolloutStatic(ctx context.Context, app domain.App, d domain.Deployment) error {
	if d.Artifact == "" {
		return s.fail(ctx, d, "no files to publish")
	}
	if ready, err := s.publishGeneration(ctx, app, &d); err != nil {
		return s.fail(ctx, d, err.Error())
	} else if !ready {
		return nil
	}
	// The entry first, then the tenant: the moment the address lands on
	// the static distribution there is something to serve.
	if err := s.publishRelease(ctx, app, d, app.Replicas == 0); err != nil {
		return fmt.Errorf("retry static publication: %w", err)
	}
	if err := s.SyncTenant(ctx, app); err != nil {
		return fmt.Errorf("retry static publication: %w", err)
	}
	if !d.GenerationPlanned {
		s.retireStack(ctx, app)
	}
	event := "Live"
	if app.Replicas == 0 {
		event = "Published, paused"
	}
	return s.finishRollout(ctx, app, d, event)
}

// retireStack removes the per-app stack an app no longer needs: a site
// that used to be a container or serverless app keeps nothing running.
// The delete is asynchronous and best effort; a stack still busy with an
// earlier operation is left for the next static deployment.
func (s *Service) retireStack(ctx context.Context, app domain.App) {
	if stacktemplate.NeedsStack(app.Runtime) {
		return
	}
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil || st.State == awsx.StackMissing || st.State == awsx.StackInProgress {
		return
	}
	if err := s.aws.Stacks.Delete(ctx, s.stackName(app)); err != nil {
		s.log.Warn("retire the app's stack after it became a static site", "app", app.Name, "err", err)
		return
	}
	s.log.Info("retiring the app's stack: it is a static site now", "app", app.Name)
	s.audit(ctx, domain.User{}, "stack.retired", &app, map[string]any{"runtime": string(app.Runtime.OrDefault())})
}

// --- serverless ---------------------------------------------------------------

func (s *Service) serverlessSpec(ctx context.Context, app domain.App, artifact string, keys []string) (stacktemplate.Spec, error) {
	spec := s.spec(app, "", keys, nil)
	spec.Runtime = domain.RuntimeServerless
	spec.Serverless = stacktemplate.Serverless{
		SitesBucket:         s.cfg.CDNSitesBucket,
		ArtifactKey:         artifact,
		Adapter:             s.adapterFor(app),
		OriginSecretArn:     "",
		ReservedConcurrency: reservedConcurrency(app.Tier),
		Warmer:              app.Tier == domain.TierReliable,
		ConfigVersion:       "0",
	}
	if app.HasDatabase {
		spec.CABundlePath = "/var/task/.platform/rds-global-bundle.pem"
	}
	return spec, nil
}

// reservedConcurrency caps how many copies of a serverless app's server
// run at once: the bound on cost and on the pooler's load.
func reservedConcurrency(t domain.AppTier) int {
	if t == domain.TierReliable {
		return 50
	}
	return 10
}

func (s *Service) rolloutServerless(ctx context.Context, app domain.App, d domain.Deployment) error {
	if _, err := s.originSecret(ctx, app); err != nil {
		return err
	}
	if d.Artifact == "" {
		return s.fail(ctx, d, "no functions to deploy")
	}
	keys, err := s.envKeys(ctx, app)
	if err != nil {
		return err
	}
	spec, err := s.serverlessSpec(ctx, app, d.Artifact, keys)
	if err != nil {
		return err
	}
	spec.RuntimeParamPrefix = d.RuntimeConfigPrefix
	spec.SecretKeys = d.RuntimeKeys
	if err := stacktemplate.Validate(spec); err != nil {
		return s.fail(ctx, d, err.Error())
	}
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil {
		return err
	}
	if st.State == awsx.StackInProgress {
		if d.StackEvent != waitingForCleanup {
			d.StackEvent = waitingForCleanup
			return s.store.UpdateDeployment(ctx, d)
		}
		return nil
	}
	shape := stacktemplate.ShapeHash(spec)
	d.StackShape = shape
	if err := s.store.UpdateDeployment(ctx, d); err != nil {
		return err
	}
	if st.State == awsx.StackMissing || st.State == awsx.StackFailed || app.ShapeHash != shape {
		// Shape changed (or first deployment): CloudFormation carries the
		// artifact too, so the functions come out running this build.
		tmpl, err := stacktemplate.Render(spec)
		if d.GenerationPlanned {
			tmpl, err = stacktemplate.Candidate(spec, d.CandidatePriority)
		}
		if err != nil {
			return s.fail(ctx, d, "render template: "+err.Error())
		}
		changed, err := s.aws.Stacks.Deploy(ctx, s.stackName(app), tmpl, s.cfg.AppStackRoleArn, s.resourceTags(app, d, "compute"))
		if err != nil {
			return s.fail(ctx, d, "CloudFormation rejected the deployment: "+err.Error())
		}
		if changed {
			d.RolloutStatus = domain.PhaseRunning
			d.StackEvent = eventCreatingFns
			if st.State == awsx.StackComplete {
				d.StackEvent = eventUpdatingFns
			}
			return s.store.UpdateDeployment(ctx, d)
		}
		// Nothing to change after all: fall through to the direct path.
		if !d.GenerationPlanned {
			if err := s.store.SetAppShapeHash(ctx, app.ID, shape); err != nil {
				return err
			}
		}
	}
	return s.finishServerless(ctx, app, d, true)
}

// finishServerless is the direct part of a serverless deploy: swap the code
// (unless CloudFormation just did), seed the tags, publish at the edge.
func (s *Service) finishServerless(ctx context.Context, app domain.App, d domain.Deployment, swapCode bool) error {
	secret, err := s.originSecret(ctx, app)
	if err != nil {
		return err
	}
	// Only $LATEST is prepared. Published aliases keep every live release
	// immutable while code, configuration and health checks are in flight.
	release := "r" + d.ID
	hosts := map[string]string{}

	if ready, err := s.prepareBackground(ctx, app, d, false); err != nil {
		return s.fail(ctx, d, err.Error())
	} else if !ready {
		return s.waitBackground(ctx, d)
	}
	for _, kind := range s.functionKinds(app) {
		extra := map[string]string{"PLATFORM_CONFIG_VERSION": release, "PLATFORM_RELEASE": release, "PLATFORM_FUNCTION_KIND": kind, "PLATFORM_SSM_PREFIX": d.RuntimeConfigPrefix}
		if d.RuntimeConfigPrefix == "" {
			extra["PLATFORM_SSM_PREFIX"] = s.paramPrefix(app)
		}
		if s.adapterFor(app) == "opennext" {
			extra["CACHE_BUCKET_KEY_PREFIX"] = app.Slug + "/cache/releases/" + release
			extra["CACHE_DYNAMO_TABLE"] = stacktemplate.ReleaseTable(s.cfg.PlatformName, app.Slug, release)
			extra["REVALIDATION_QUEUE_URL"] = fmt.Sprintf("https://sqs.%s.amazonaws.com/%s/%s", s.cfg.AWSRegion, s.cfg.AWSAccountID, stacktemplate.ReleaseQueue(s.cfg.PlatformName, app.Slug, release))
			extra["PLATFORM_SERVER_FUNCTION"] = s.functionName(app, "server") + ":" + release
		}
		if kind == "image" {
			extra["BUCKET_KEY_PREFIX"] = d.Artifact + "/assets"
		}
		if kind == "warmer" {
			extra["FUNCTION_NAME"] = s.functionName(app, "server") + ":" + release
		}
		host, err := s.aws.Functions.Release(ctx, s.functionName(app, kind), s.cfg.CDNSitesBucket, d.Artifact+"/functions/"+kind+".zip", release, extra, "", secret)
		if err != nil {
			return s.fail(ctx, d, fmt.Sprintf("prepare %s: %v", kind, err))
		}
		hosts[kind] = host
	}
	d.Release = hosts
	if err := s.store.UpdateDeployment(ctx, d); err != nil {
		return err
	}

	if !d.BackgroundSeeded {
		if s.adapterFor(app) == "opennext" {
			if copier, ok := s.aws.Sites.(interface {
				CopyPrefix(context.Context, string, string, string) error
			}); ok {
				if err := copier.CopyPrefix(ctx, s.cfg.CDNSitesBucket, d.Artifact+"/cache/", app.Slug+"/cache/releases/"+release+"/"); err != nil {
					return err
				}
			}
		}
		if err := s.seedTags(ctx, app, d); err != nil {
			return s.fail(ctx, d, "seed ISR tags: "+err.Error())
		}
		d.BackgroundSeeded = true
		if err := s.store.UpdateDeployment(ctx, d); err != nil {
			return err
		}
	}

	if ready, err := s.prepareBackground(ctx, app, d, true); err != nil {
		return s.fail(ctx, d, err.Error())
	} else if !ready {
		return s.waitBackground(ctx, d)
	}
	health := app.HealthPath
	if health == "" {
		health = "/"
	}
	if _, err := s.aws.Functions.Release(ctx, s.functionName(app, "server"), s.cfg.CDNSitesBucket, d.Artifact+"/functions/server.zip", release, nil, health, secret); err != nil {
		return s.fail(ctx, d, err.Error())
	}
	if ready, err := s.publishGeneration(ctx, app, &d); err != nil {
		return s.fail(ctx, d, err.Error())
	} else if !ready {
		return nil
	}
	if err := s.SyncTenant(ctx, app); err != nil {
		return s.fail(ctx, d, humanEdgeFailure(err))
	}
	if err := s.publishRelease(ctx, app, d, app.Replicas == 0); err != nil {
		return s.fail(ctx, d, humanEdgeFailure(err))
	}
	if app.Tier == domain.TierReliable {
		if scheduler, ok := s.aws.Workloads.(interface {
			TargetSchedule(context.Context, string, string, bool) error
		}); ok {
			arn := fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s:%s", s.cfg.AWSRegion, s.cfg.AWSAccountID, s.functionName(app, "warmer"), release)
			if err := scheduler.TargetSchedule(ctx, s.serviceName(app)+"-warmer", arn, app.Replicas > 0); err != nil {
				return err
			}
		}
	}
	event := "Live"
	if app.Replicas == 0 {
		event = "Published, paused"
	}
	return s.finishRollout(ctx, app, d, event)
}

// functionKinds are the zips a serverless app's build produced that its
// stack has a function for. Every build packages the platform's warmer;
// only a reliable-tier stack creates the function.
func (s *Service) functionKinds(app domain.App) []string {
	kinds := []string{"server"}
	if s.adapterFor(app) == "opennext" {
		kinds = append(kinds, "image", "revalidation")
	}
	if app.Tier == domain.TierReliable {
		kinds = append(kinds, "warmer")
	}
	return kinds
}

func (s *Service) functionName(app domain.App, kind string) string {
	return s.cfg.PlatformName + "-app-" + stacktemplate.ResourceSlug(app.Slug, app.ResourceGeneration) + "-" + kind
}

// seedTags loads the build's ISR tag cache into the app's table by
// invoking the revalidation function with the seed payload the build
// uploaded. Only OpenNext has one; a build without tags uploads nothing.
func (s *Service) seedTags(ctx context.Context, app domain.App, d domain.Deployment) error {
	if s.adapterFor(app) != "opennext" || s.aws.Sites == nil {
		return nil
	}
	raw, err := s.aws.Sites.Get(ctx, s.cfg.CDNSitesBucket, d.Artifact+"/dynamodb-cache.json")
	if errors.Is(err, awsx.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"platformSeed": items})
	_, err = s.aws.Functions.Invoke(ctx, s.functionName(app, "revalidation")+":r"+d.ID, payload)
	return err
}

// A changed variable needs no configuration change: the redeploy that
// follows swaps the code (the same zip again), and Lambda replaces every
// sandbox on a code update, so the wrapper re-reads SSM at the next cold
// start.

func isMissing(err error) bool {
	return err != nil && (errors.Is(err, awsx.ErrNotFound) || strings.Contains(err.Error(), "ResourceNotFoundException") || strings.Contains(err.Error(), "Function not found"))
}

// --- container ----------------------------------------------------------------

// rolloutContainer: CloudFormation when the shape changed, the ECS API when
// only the image did.
func (s *Service) rolloutContainer(ctx context.Context, app domain.App, d domain.Deployment, spec stacktemplate.Spec) error {
	shape := stacktemplate.ShapeHash(spec)
	d.StackShape = shape
	if err := s.store.UpdateDeployment(ctx, d); err != nil {
		return err
	}
	st, err := s.aws.Stacks.Status(ctx, s.stackName(app))
	if err != nil {
		return err
	}
	direct := s.aws.Services != nil && st.State == awsx.StackComplete && app.ShapeHash == shape && !spec.Headless
	if !direct {
		if !d.GenerationPlanned {
			if err := s.clearOrphanBucket(ctx, app); err != nil {
				return s.fail(ctx, d, err.Error())
			}
		}
		tmpl, err := stacktemplate.Render(spec)
		if d.GenerationPlanned {
			tmpl, err = stacktemplate.Candidate(spec, d.CandidatePriority)
		}
		if err != nil {
			return s.fail(ctx, d, "render template: "+err.Error())
		}
		changed, err := s.aws.Stacks.Deploy(ctx, s.stackName(app), tmpl, s.cfg.AppStackRoleArn, s.resourceTags(app, d, "compute"))
		if err != nil {
			return s.fail(ctx, d, "CloudFormation rejected the deployment: "+err.Error())
		}
		if changed {
			d.RolloutStatus = domain.PhaseRunning
			d.StackEvent = eventRollingOut
			return s.store.UpdateDeployment(ctx, d)
		}
		if s.aws.Services == nil || spec.Headless {
			// Same template as what is live. Nothing runs for a job app;
			// for a service without the ECS client, this is all we can do.
			return s.finishRollout(ctx, app, d, eventRestartedCurrent)
		}
	}
	// Direct: a new revision with this image (or the same one, forced) and
	// an UpdateService. CloudFormation is not involved.
	service := s.serviceName(app)
	if d.TaskDefinition == "" {
		cur, err := s.aws.Services.TaskDefinition(ctx, s.cfg.ECSCluster, service)
		if err != nil {
			return s.fail(ctx, d, "read the app's service: "+err.Error())
		}
		td, err := s.aws.Services.RegisterWithImage(ctx, cur, d.ImageURI, d.RuntimeConfigPrefix)
		if err != nil {
			return s.fail(ctx, d, "register the new version: "+err.Error())
		}
		d.TaskDefinition, d.PreviousTaskDefinition, d.RolloutDriver = td, cur, "ecs"
		d.RolloutStartedAt = time.Now()
		if err := s.store.UpdateDeployment(ctx, d); err != nil {
			return err
		}
	}
	// A distinct revision also refreshes secrets. No forced deployment:
	// repeating UpdateService after a lost DB write must be idempotent.
	if err := s.aws.Services.Update(ctx, s.cfg.ECSCluster, service, d.TaskDefinition, false); err != nil {
		return err
	}
	s.log.Info("direct rollout started", "app", app.Name, "deployment", d.Number, "taskDefinition", d.TaskDefinition)
	d.RolloutStatus = domain.PhaseRunning
	d.StackEvent = eventRollingOut
	return s.store.UpdateDeployment(ctx, d)
}

// pollService follows a direct rollout: the service's newest deployment,
// with what the load balancer sees at the health path once it has had a minute.
func (s *Service) pollService(ctx context.Context, app domain.App, d domain.Deployment) error {
	st, err := s.aws.Services.Rollout(ctx, s.cfg.ECSCluster, s.serviceName(app))
	if err != nil {
		if errors.Is(err, awsx.ErrNotFound) {
			return s.fail(ctx, d, "the app's service no longer exists")
		}
		return err
	}
	if d.RolloutDriver == "ecs-cancel" {
		if st.TaskDefinition == d.PreviousTaskDefinition && st.Status == "completed" {
			return s.fail(ctx, d, d.CancelReason+"; the previous version was restored")
		}
		if st.TaskDefinition != d.PreviousTaskDefinition {
			return s.aws.Services.Update(ctx, s.cfg.ECSCluster, s.serviceName(app), d.PreviousTaskDefinition, false)
		}
		if st.Status == "failed" {
			return fmt.Errorf("cancellation is waiting for the previous service revision to recover: %s", st.Reason)
		}
		return nil
	}
	var health string
	if time.Since(d.StartedAt) > time.Minute {
		health = s.healthDetail(ctx, app)
	}
	switch st.Status {
	case "completed":
		if d.TaskDefinition != "" && st.TaskDefinition != d.TaskDefinition {
			if !d.RolloutStartedAt.IsZero() && time.Since(d.RolloutStartedAt) < 30*time.Second {
				return nil
			}
			return s.fail(ctx, d, "ECS restored the previous version; the requested release did not become healthy")
		}
		return s.finishRollout(ctx, app, d, "Live")
	case "failed":
		return s.fail(ctx, d, withHealth(humanFailure(st.Reason, s.cfg.ProductName), d.StackEvent))
	}
	if time.Since(d.StartedAt) > rolloutTimeout {
		return s.fail(ctx, d, fmt.Sprintf("The new version has not become healthy after %d minutes. %sThe previous version keeps serving.", int(rolloutTimeout.Minutes()), healthClause(health)))
	}
	event := eventRollingOut
	if st.Desired > 0 {
		event = fmt.Sprintf("Rolling out (%d of %d running)", st.Running, st.Desired)
	}
	if health != "" {
		event += healthSep + health
	}
	if d.StackEvent != event {
		d.StackEvent = event
		return s.store.UpdateDeployment(ctx, d)
	}
	return nil
}

func healthClause(health string) string {
	if health == "" {
		return ""
	}
	return "Last seen: " + health + " "
}

// --- wording -----------------------------------------------------------------

func humanEdgeFailure(err error) string {
	if errors.Is(err, ErrEdgeUnavailable) {
		return err.Error()
	}
	return "The edge did not take the deployment: " + err.Error()
}

func humanFunctionFailure(kind string, err error) string {
	return "Updating the " + kind + " function failed: " + err.Error()
}

// envKeys are the app's variable names, for the stack.
func (s *Service) envKeys(ctx context.Context, app domain.App) ([]string, error) {
	vars, err := s.store.ListEnvVars(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(vars))
	for _, v := range vars {
		keys = append(keys, v.Key)
	}
	return keys, nil
}

// Retain recent releases for rollback and give in-flight requests a full day
// before reclaiming Lambda's regional code storage.
func (s *Service) pruneFunctionReleases(ctx context.Context, app domain.App, live domain.Deployment) {
	cleaner, ok := s.aws.Functions.(interface {
		DeleteRelease(context.Context, string, string) error
	})
	if !ok {
		return
	}
	deps, err := s.store.ListDeployments(ctx, app.ID, 200)
	if err != nil {
		return
	}
	for i, d := range deps {
		if i < keptArtifacts || d.ID == live.ID || d.InProgress() || time.Since(d.StartedAt) < 24*time.Hour {
			continue
		}
		for _, kind := range []string{"server", "image", "revalidation", "warmer"} {
			if err := cleaner.DeleteRelease(ctx, s.functionName(app, kind), "r"+d.ID); err != nil {
				s.log.Warn("prune function release", "app", app.ID, "release", d.ID, "kind", kind, "err", err)
			}
		}
	}
}

func (s *Service) backgroundStack(app domain.App, d domain.Deployment) string {
	return s.stackName(app) + "-release-" + d.ID
}
func (s *Service) prepareBackground(ctx context.Context, app domain.App, d domain.Deployment, bind bool) (bool, error) {
	if s.adapterFor(app) != "opennext" {
		return true, nil
	}
	owner, ok := s.aws.Stacks.(interface {
		EnsureReleaseResources(context.Context, string, string, string, map[string]string, bool) (bool, error)
	})
	if !ok {
		return true, nil
	}
	spec, err := s.serverlessSpec(ctx, app, d.Artifact, d.RuntimeKeys)
	if err != nil {
		return false, err
	}
	tmpl, err := stacktemplate.ReleaseResources(spec, "r"+d.ID, bind)
	if err != nil {
		return false, err
	}
	return owner.EnsureReleaseResources(ctx, s.backgroundStack(app, d), tmpl, s.cfg.AppStackRoleArn, s.resourceTags(app, d, "background"), bind)
}
func (s *Service) waitBackground(ctx context.Context, d domain.Deployment) error {
	d.RolloutStatus = domain.PhaseRunning
	d.StackEvent = "Preparing release background resources"
	return s.store.UpdateDeployment(ctx, d)
}
