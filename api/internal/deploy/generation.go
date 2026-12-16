package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/stacktemplate"
	"airstrip/api/internal/store"
)

type generationStore interface {
	ReserveResources(context.Context, string, domain.QuotaSnapshot, []domain.ResourceClaim) error
	ResourceClaims(context.Context, string) ([]domain.ResourceClaim, error)
	SetResourceClaimState(context.Context, string, string, string) error
	ReserveCandidatePriority(context.Context, string) (int, error)
	ReleaseCandidatePriority(context.Context, string) error
}
type templateReader interface {
	Template(context.Context, string) (string, error)
}

func (s *Service) rootStack(app domain.App) string {
	return stacktemplate.StackName(s.cfg.PlatformName, app.Slug)
}
func (s *Service) jobScheduleName(app domain.App, name string) string {
	return s.rootStack(app) + "-" + name
}
func (s *Service) claim(app domain.App, d domain.Deployment, kind, name string, units map[string]int64) domain.ResourceClaim {
	return domain.ResourceClaim{ID: d.ID + "/" + kind, AppID: app.ID, WorkspaceID: app.WorkspaceID, DeploymentID: d.ID, Region: s.cfg.AWSRegion, Kind: kind, Name: name, Units: units}
}
func (s *Service) reserveClaims(ctx context.Context, app domain.App, claims []domain.ResourceClaim) error {
	st, ok := s.store.(generationStore)
	if !ok {
		return nil
	}
	current, err := st.ResourceClaims(ctx, app.ID)
	if err != nil {
		return err
	}
	var pending []domain.ResourceClaim
	for _, want := range claims {
		found := false
		for _, have := range current {
			if have.ID == want.ID {
				if have.Kind != want.Kind || have.Name != want.Name || have.Region != want.Region {
					return fmt.Errorf("resource reservation identity changed")
				}
				for k, n := range want.Units {
					if n > have.Units[k] {
						return fmt.Errorf("release resource requirements changed after admission; retry with a new deployment")
					}
				}
				found = true
				break
			}
		}
		if !found {
			pending = append(pending, want)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	if s.aws.Quotas == nil {
		return fmt.Errorf("regional quota reader unavailable")
	}
	sample, err := s.aws.Quotas.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("read regional capacity: %w", err)
	}
	return st.ReserveResources(ctx, s.cfg.AWSRegion, sample, pending)
}

func (s *Service) generationSpec(ctx context.Context, app domain.App, d domain.Deployment) (stacktemplate.Spec, error) {
	jobs := d.RolloutJobs
	spec := s.spec(app, d.ImageURI, d.RuntimeKeys, jobs)
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		var err error
		spec, err = s.serverlessSpec(ctx, app, d.Artifact, d.RuntimeKeys)
		if err != nil {
			return spec, err
		}
	}
	spec.RuntimeParamPrefix = d.RuntimeConfigPrefix
	if s.ExtraHosts != nil && !spec.Headless {
		hosts, err := s.ExtraHosts(ctx, app.ID)
		if err != nil {
			return spec, err
		}
		spec.ExtraHosts = hosts
	}
	return spec, nil
}

// Record the selected generation and its predecessor before touching AWS.
func (s *Service) planGeneration(ctx context.Context, app domain.App, d *domain.Deployment) (domain.App, error) {
	st, ok := s.store.(generationStore)
	if !ok {
		return app, nil
	}
	if d.GenerationPlanned && d.RolloutApp != nil {
		return *d.RolloutApp, nil
	}
	if d.Runtime.Valid() && d.Runtime.OrDefault() != app.Runtime.OrDefault() {
		return app, fmt.Errorf("runtime changed while this build was running; a new build is required")
	}
	jobs, err := s.store.ListCronJobs(ctx, app.ID)
	if err != nil {
		return app, err
	}
	d.RolloutJobs = jobs
	if app.Runtime.OrDefault() != domain.RuntimeContainer && len(jobs) > 0 {
		return app, fmt.Errorf("remove scheduled container jobs before changing runtime")
	}
	spec, err := s.generationSpec(ctx, app, *d)
	if err != nil {
		return app, err
	}
	vars, err := s.store.ListEnvVars(ctx, app.ID)
	if err != nil {
		return app, err
	}
	for _, v := range vars {
		spec.SecretKeys = append(spec.SecretKeys, v.Key)
	}
	shape := stacktemplate.ShapeHash(spec)
	live, err := s.store.LiveDeployment(ctx, app.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return app, err
	}
	d.PreviousDeploymentID = live.ID
	d.NewGeneration = live.ID == "" || live.RolloutApp == nil || live.RolloutApp.ResourceGeneration == "" || live.RolloutApp.Runtime.OrDefault() != app.Runtime.OrDefault() || live.RolloutApp.Tier != app.Tier || app.ShapeHash != shape
	if d.NewGeneration {
		claims, err := st.ResourceClaims(ctx, app.ID)
		if err != nil {
			return app, err
		}
		count := 0
		for _, c := range claims {
			if c.Kind == "compute" {
				count++
			}
		}
		if count >= 2 {
			return app, fmt.Errorf("the previous replacement is still draining or cleaning up; retry after cleanup finishes")
		}
		app.ResourceGeneration = d.ID
		if app.Runtime.OrDefault() == domain.RuntimeContainer && app.Kind != domain.AppKindJob {
			priority, err := st.ReserveCandidatePriority(ctx, d.ID)
			if err != nil {
				return app, err
			}
			d.CandidatePriority = priority
		}
	} else {
		app.ResourceGeneration = live.RolloutApp.ResourceGeneration
	}
	hash, err := s.configHashWithBuild(ctx, app, d.BuildKey)
	if err != nil {
		return app, err
	}
	d.ConfigHash = hash
	if d.RolloutStartedAt.IsZero() {
		d.RolloutStartedAt = time.Now()
	}
	d.StackShape = shape
	d.RolloutApp = &app
	d.GenerationPlanned = true
	return app, s.store.UpdateDeployment(ctx, *d)
}

func (s *Service) admitGeneration(ctx context.Context, app domain.App, d domain.Deployment) error {
	if !d.GenerationPlanned || app.Runtime.OrDefault() == domain.RuntimeStatic && !app.HasStorage {
		return nil
	}
	root := s.claim(app, d, "root", s.rootStack(app), map[string]int64{"stacks": 1, "ssm_parameters": 1})
	root.ID = app.ID + "/root"
	claims := []domain.ResourceClaim{root}
	if app.Runtime.OrDefault() == domain.RuntimeContainer && app.Kind != domain.AppKindJob {
		route := s.claim(app, d, "root-route", s.rootStack(app)+"/route", map[string]int64{"alb_rules": 1})
		route.ID = app.ID + "/route"
		claims = append(claims, route)
	}
	if app.Runtime.HasServer() && d.NewGeneration {
		units := map[string]int64{"stacks": 1}
		if app.Runtime.OrDefault() == domain.RuntimeContainer {
			metric := "fargate_spot_cpu"
			if app.Tier == domain.TierReliable {
				metric = "fargate_cpu"
			}
			units[metric] = int64(app.CPU * app.Replicas * 2) // retain capacity for a rolling code update
			if app.Kind != domain.AppKindJob {
				units["alb_rules"] = 1
				units["target_groups"] = 1
			}
		}
		if app.Runtime.OrDefault() == domain.RuntimeServerless {
			units["lambda_reserved"] = int64(reservedConcurrency(app.Tier))
			if s.adapterFor(app) == "opennext" {
				units["lambda_reserved"] += 4
			}
			if app.Tier == domain.TierReliable {
				units["lambda_reserved"]++
			}
		}
		claims = append(claims, s.claim(app, d, "compute", s.stackName(app), units))
	}
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		if s.aws.Quotas == nil {
			return fmt.Errorf("regional quota reader unavailable")
		}
		var keys []string
		for _, kind := range s.functionKinds(app) {
			keys = append(keys, d.Artifact+"/functions/"+kind+".zip")
		}
		bytes, err := s.aws.Quotas.PackageBytes(ctx, s.cfg.CDNSitesBucket, keys)
		if err != nil {
			return err
		}
		claims = append(claims, s.claim(app, d, "function-code", s.stackName(app)+"/r"+d.ID, map[string]int64{"lambda_code_bytes": 2 * bytes}))
		if s.adapterFor(app) == "opennext" {
			claims = append(claims, s.claim(app, d, "background", s.backgroundStack(app, d), map[string]int64{"stacks": 1}))
		}
	}
	return s.reserveClaims(ctx, app, claims)
}

// Before a first candidate needs storage, create only the stable data resources.
func (s *Service) prepareRoot(ctx context.Context, app domain.App, d *domain.Deployment) (bool, error) {
	if !d.GenerationPlanned || app.Runtime.OrDefault() == domain.RuntimeStatic && !app.HasStorage {
		return true, nil
	}
	name := s.rootStack(app)
	status, err := s.aws.Stacks.Status(ctx, name)
	if err != nil {
		return false, err
	}
	if status.State == awsx.StackInProgress {
		return false, nil
	}
	if status.State == awsx.StackFailed && status.Raw != "UPDATE_ROLLBACK_COMPLETE" {
		return false, fmt.Errorf("shared resource stack needs recovery: %s", status.Raw)
	}
	if status.State != awsx.StackMissing {
		if reader, ok := s.aws.Stacks.(templateReader); ok {
			current, err := reader.Template(ctx, name)
			if err != nil {
				return false, err
			}
			spec, err := s.generationSpec(ctx, app, *d)
			if err != nil {
				return false, err
			}
			withData, err := stacktemplate.PrepareData(spec, current)
			if err != nil {
				return false, err
			}
			if !sameTemplate(current, withData) {
				_, err = s.aws.Stacks.Deploy(ctx, name, withData, s.cfg.AppStackRoleArn, s.resourceTags(app, *d, "root"))
				return false, err
			}
		}
		if reader, ok := s.aws.Stacks.(templateReader); ok && d.PreviousRootTemplate == "" {
			raw, err := reader.Template(ctx, name)
			if err != nil {
				return false, err
			}
			d.PreviousRootTemplate = raw
			if err := s.store.UpdateDeployment(ctx, *d); err != nil {
				return false, err
			}
		}
		if st, ok := s.store.(generationStore); ok {
			if err := st.SetResourceClaimState(ctx, app.ID+"/root", "active", ""); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	spec, err := s.generationSpec(ctx, app, *d)
	if err != nil {
		return false, err
	}
	raw, err := stacktemplate.Shared(spec, nil, "", false)
	if err != nil {
		return false, err
	}
	_, err = s.aws.Stacks.Deploy(ctx, name, raw, s.cfg.AppStackRoleArn, s.resourceTags(app, *d, "root"))
	return false, err
}

func (s *Service) resourceTags(app domain.App, d domain.Deployment, kind string) map[string]string {
	tags := s.tags(app)
	tags["app-id"] = app.ID
	tags["deployment-id"] = d.ID
	tags["resource-kind"] = kind
	tags["generation"] = app.ResourceGeneration
	return tags
}

func sameTemplate(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	return hashJSON(x) == hashJSON(y)
}

// Publication updates only stable routing/schedules after candidate health.
// Older compute remains present until the new release has been committed and
// the drain period has elapsed. A lost response is reconciled by template.
func (s *Service) publishGeneration(ctx context.Context, app domain.App, d *domain.Deployment) (bool, error) {
	if !d.GenerationPlanned {
		return true, nil
	}
	if d.PublicationPhase == "edge" || d.PublicationPhase == "committed" {
		return true, nil
	}
	if app.Runtime.OrDefault() == domain.RuntimeStatic {
		d.PublicationPhase = "edge"
		return true, s.store.UpdateDeployment(ctx, *d)
	}
	reader, ok := s.aws.Stacks.(templateReader)
	if !ok {
		return false, fmt.Errorf("publication template reader unavailable")
	}
	if d.PublicationPhase == "" {
		spec, err := s.generationSpec(ctx, app, *d)
		if err != nil {
			return false, err
		}
		outputs := map[string]string{}
		if app.Runtime.OrDefault() == domain.RuntimeContainer {
			outputs, err = s.aws.Stacks.Outputs(ctx, s.stackName(app))
			if err != nil {
				return false, err
			}
			if d.TaskDefinition != "" {
				outputs["TaskDefinitionArn"] = d.TaskDefinition
			}
			if !spec.Headless && outputs["TargetGroupArn"] == "" {
				return false, fmt.Errorf("healthy candidate target group is unavailable")
			}
		}
		previous, err := reader.Template(ctx, s.rootStack(app))
		if err != nil {
			return false, err
		}
		raw, err := stacktemplate.Shared(spec, outputs, previous, true)
		if err != nil {
			return false, err
		}
		d.PreviousRootTemplate = previous
		d.PublicationTemplate = raw
		d.PublicationPhase = "root"
		d.RolloutStatus = domain.PhaseRunning
		if err := s.store.UpdateDeployment(ctx, *d); err != nil {
			return false, err
		}
	}
	status, err := s.aws.Stacks.Status(ctx, s.rootStack(app))
	if err != nil {
		return false, err
	}
	if status.State == awsx.StackInProgress {
		return false, nil
	}
	if status.State == awsx.StackFailed {
		return false, fmt.Errorf("publication stack failed: %s", status.Reason)
	}
	current, err := reader.Template(ctx, s.rootStack(app))
	if err != nil {
		return false, err
	}
	if !sameTemplate(current, d.PublicationTemplate) {
		_, err = s.aws.Stacks.Deploy(ctx, s.rootStack(app), d.PublicationTemplate, s.cfg.AppStackRoleArn, s.resourceTags(app, *d, "root"))
		return false, err
	}
	d.PublicationPhase = "edge"
	return true, s.store.UpdateDeployment(ctx, *d)
}

func (s *Service) recoverGeneration(ctx context.Context, app domain.App, d domain.Deployment) error {
	if !d.NewGeneration && d.RolloutDriver == "ecs" && d.PreviousTaskDefinition != "" && d.RolloutApp != nil {
		if s.aws.Services == nil {
			return fmt.Errorf("service recovery unavailable")
		}
		name := s.serviceName(*d.RolloutApp)
		state, err := s.aws.Services.Rollout(ctx, s.cfg.ECSCluster, name)
		if err != nil {
			return err
		}
		if state.TaskDefinition != d.PreviousTaskDefinition {
			return s.aws.Services.Update(ctx, s.cfg.ECSCluster, name, d.PreviousTaskDefinition, false)
		}
		if state.Status != "completed" {
			return nil
		}
	}
	if d.PreviousRootTemplate != "" {
		reader, ok := s.aws.Stacks.(templateReader)
		if !ok {
			return fmt.Errorf("recovery template reader unavailable")
		}
		status, err := s.aws.Stacks.Status(ctx, s.rootStack(app))
		if err != nil {
			return err
		}
		if status.State == awsx.StackInProgress {
			return nil
		}
		if status.State != awsx.StackComplete && status.Raw != "UPDATE_ROLLBACK_COMPLETE" {
			return fmt.Errorf("shared resource recovery is incomplete: %s", status.Raw)
		}
		raw, err := reader.Template(ctx, s.rootStack(app))
		if err != nil {
			return err
		}
		if !sameTemplate(raw, d.PreviousRootTemplate) {
			_, err = s.aws.Stacks.Deploy(ctx, s.rootStack(app), d.PreviousRootTemplate, s.cfg.AppStackRoleArn, s.resourceTags(app, d, "root"))
			return err
		}
	}
	if d.PreviousDeploymentID != "" {
		previous, err := s.store.GetDeploymentByID(ctx, d.PreviousDeploymentID)
		if err != nil {
			return err
		}
		old := app
		if previous.RolloutApp != nil {
			old = *previous.RolloutApp
		} else {
			old.ResourceGeneration = ""
			if previous.Runtime.Valid() {
				old.Runtime = previous.Runtime
			}
		}
		if old.Runtime.OrDefault() != domain.RuntimeContainer {
			paused := old.Replicas == 0
			if st, ok := s.store.(spendingStore); ok {
				suspended, err := st.BillingWorkloadSuspended(ctx, app.ID)
				if err != nil {
					return err
				}
				paused = paused || suspended
			}
			if err := s.publishReleasePointer(ctx, old, previous, paused, false); err != nil {
				return err
			}
		}
		if err := s.SyncTenant(ctx, old); err != nil {
			return err
		}
	}
	d.PublicationPhase = "recovered"
	if err := s.store.UpdateDeployment(ctx, d); err != nil {
		return err
	}
	return s.fail(ctx, d, d.PublicationError+"; the previous release was restored")
}

const generationDrain = 15 * time.Minute
