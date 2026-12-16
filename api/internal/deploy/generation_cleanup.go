package deploy

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/stacktemplate"
	"airstrip/api/internal/store"
)

// trimRoot runs only after publication committed and the old release drained.
// It removes legacy compute ownership while retaining shared data and routing.
func (s *Service) trimRoot(ctx context.Context, app domain.App, live domain.Deployment) (bool, error) {
	if !live.GenerationPlanned || live.RolloutApp == nil || live.FinishedAt == nil || time.Since(*live.FinishedAt) < generationDrain {
		return false, nil
	}
	deps, err := s.store.ListInProgress(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range deps {
		if d.AppID == app.ID {
			return false, nil
		}
	}
	wantsStorage := app.HasStorage
	app = *live.RolloutApp
	reader, ok := s.aws.Stacks.(templateReader)
	if !ok {
		return false, fmt.Errorf("root cleanup template reader unavailable")
	}
	status, err := s.aws.Stacks.Status(ctx, s.rootStack(app))
	if err != nil {
		return false, err
	}
	if status.State == awsx.StackMissing {
		return true, nil
	}
	if status.State == awsx.StackInProgress {
		return false, nil
	}
	if status.State != awsx.StackComplete && status.Raw != "UPDATE_ROLLBACK_COMPLETE" {
		return false, fmt.Errorf("shared resource cleanup awaits stack recovery: %s", status.Raw)
	}
	spec, err := s.generationSpec(ctx, app, live)
	if err != nil {
		return false, err
	}
	outputs := map[string]string{}
	if app.Runtime.OrDefault() == domain.RuntimeContainer {
		outputs, err = s.aws.Stacks.Outputs(ctx, s.stackName(app))
		if err != nil {
			return false, err
		}
		if live.TaskDefinition != "" {
			outputs["TaskDefinitionArn"] = live.TaskDefinition
		}
		if !spec.Headless && outputs["TargetGroupArn"] == "" {
			return false, fmt.Errorf("live target unavailable; refusing root cleanup")
		}
	}
	current, err := reader.Template(ctx, s.rootStack(app))
	if err != nil {
		return false, err
	}
	want, err := stacktemplate.Shared(spec, outputs, current, false)
	if err != nil {
		return false, err
	}
	removeStorage := !wantsStorage && !app.HasStorage && app.StorageRetentionDays > 0
	if removeStorage {
		if st, ok := s.store.(generationStore); ok {
			claims, err := st.ResourceClaims(ctx, app.ID)
			if err != nil {
				return false, err
			}
			for _, c := range claims {
				if c.Kind == "compute" && c.Name != s.stackName(app) {
					removeStorage = false
					break
				}
			}
		}
	}
	if removeStorage {
		want, err = stacktemplate.RemoveSharedStorage(spec, want)
		if err != nil {
			return false, err
		}
	}
	if !sameTemplate(want, current) {
		_, err = s.aws.Stacks.Deploy(ctx, s.rootStack(app), want, s.cfg.AppStackRoleArn, s.resourceTags(app, live, "root"))
		return false, err
	}
	if removeStorage && s.aws.Buckets != nil {
		if err := s.aws.Buckets.EmptyAndDelete(ctx, stacktemplate.BucketName(s.cfg.PlatformName, app.Slug, s.cfg.AWSAccountID)); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Service) reconcileClaims(ctx context.Context) error {
	st, ok := s.store.(generationStore)
	if !ok {
		return nil
	}
	claims, err := st.ResourceClaims(ctx, "")
	if err != nil {
		return err
	}
	// Routes must be detached before deleting a target group; background event
	// mappings must be removed before deleting their functions.
	order := map[string]int{"root": 0, "background": 1, "function-code": 2, "parameters": 3, "compute": 4}
	// The list is small per app; a stable sort keeps oldest work first.
	sort.SliceStable(claims, func(i, j int) bool { return order[claims[i].Kind] < order[claims[j].Kind] })
	var failures []error
	if inventory, ok := s.aws.Stacks.(interface {
		ManagedStacks(context.Context, string, string) ([]awsx.ManagedStack, error)
	}); ok {
		if recorder, ok := s.store.(interface {
			DiscoverResource(context.Context, string, string, map[string]string) error
		}); ok {
			found, err := inventory.ManagedStacks(ctx, s.cfg.PlatformName, s.cfg.Stage)
			if err != nil {
				failures = append(failures, err)
			} else {
				known := map[string]bool{}
				for _, c := range claims {
					known[c.Name] = true
				}
				for _, resource := range found {
					if known[resource.Name] || !strings.HasPrefix(resource.Name, s.cfg.PlatformName+"-app-") {
						continue
					}
					kind := resource.Tags["resource-kind"]
					if kind == "" && resource.Name == stacktemplate.StackName(s.cfg.PlatformName, resource.Tags["app"]) {
						resource.Tags["resource-kind"] = "root"
					} else if kind != "root" && kind != "compute" && kind != "background" {
						continue
					}
					if err := recorder.DiscoverResource(ctx, s.cfg.AWSRegion, resource.Name, resource.Tags); err != nil {
						failures = append(failures, err)
					}
				}
			}
		}
	}
	for _, claim := range claims {
		err := s.withAppLock(ctx, claim.AppID, func(ctx context.Context) error { return s.reconcileClaim(ctx, st, claim, claims) })
		if err != nil && !errors.Is(err, ErrBusy) {
			failures = append(failures, fmt.Errorf("resource %s: %w", claim.ID, err))
		}
	}
	if cleaner, ok := s.store.(interface{ CleanupUnusedCandidatePriorities(context.Context) error }); ok {
		failures = append(failures, cleaner.CleanupUnusedCandidatePriorities(ctx))
	}
	return errors.Join(failures...)
}

func (s *Service) reconcileClaim(ctx context.Context, st generationStore, c domain.ResourceClaim, all []domain.ResourceClaim) error {
	app, err := s.store.GetAppByID(ctx, c.AppID)
	missing := errors.Is(err, store.ErrNotFound)
	if err != nil && !missing {
		return err
	}
	deleting := missing || app.Status == domain.AppStatusDeleting
	var live domain.Deployment
	if !deleting {
		live, err = s.store.LiveDeployment(ctx, c.AppID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		deps, err := s.store.ListInProgress(ctx)
		if err != nil {
			return err
		}
		for _, d := range deps {
			if d.AppID != c.AppID {
				continue
			}
			if c.Kind == "build-parameters" && d.BuildStatus != domain.PhasePending && d.BuildStatus != domain.PhaseRunning {
				continue
			}
			if d.ID == c.DeploymentID || (c.Kind == "compute" && d.RolloutApp != nil && s.stackName(*d.RolloutApp) == c.Name) {
				return nil
			}
		}
		if c.Kind == "root" {
			_, err := s.trimRoot(ctx, app, live)
			return err
		}
		if c.Kind == "root-route" {
			return nil
		} // stable route capacity is reserved for the app lifetime
		if c.Kind == "compute" && live.RolloutApp != nil && live.RolloutApp.Runtime.HasServer() && s.stackName(*live.RolloutApp) == c.Name {
			return nil
		}
		if c.Kind != "compute" && c.Kind != "build-parameters" && live.ID == c.DeploymentID {
			return nil
		}
	}
	d, dErr := s.store.GetDeploymentByID(ctx, c.DeploymentID)
	if dErr != nil && !errors.Is(dErr, store.ErrNotFound) {
		return dErr
	}
	failed := dErr == nil && d.FinishedAt != nil && d.RolloutStatus != domain.PhaseSucceeded
	obsoleteGeneration := false
	if d.RolloutApp != nil && live.RolloutApp != nil {
		obsoleteGeneration = d.RolloutApp.ResourceGeneration != live.RolloutApp.ResourceGeneration || !live.RolloutApp.Runtime.HasServer()
	}
	if !deleting && !failed && c.Kind != "build-parameters" {
		if dErr != nil {
			return fmt.Errorf("owner exists but deployment evidence is missing; resource quarantined")
		}
		if c.Kind == "compute" || (obsoleteGeneration && (c.Kind == "background" || c.Kind == "function-code")) {
			ready, err := s.trimRoot(ctx, app, live)
			if err != nil {
				return err
			}
			if !ready {
				return nil
			}
		} else if d.FinishedAt == nil || time.Since(*d.FinishedAt) < releaseRetention {
			return nil
		}
	}
	if err := st.SetResourceClaimState(ctx, c.ID, "deleting", ""); err != nil {
		return err
	}
	switch c.Kind {
	case "build-parameters":
		if c.Name != s.tokenParam(domain.Deployment{ID: c.DeploymentID}) {
			return fmt.Errorf("invalid build parameter cleanup scope")
		}
		if err := s.aws.SSM.Delete(ctx, c.Name); err != nil {
			return err
		}
		if err := s.aws.SSM.DeleteByPrefix(ctx, c.Name+"-vars/"); err != nil {
			return err
		}
	case "root-route":
		name, ok := strings.CutSuffix(c.Name, "/route")
		if !ok {
			return fmt.Errorf("invalid root route scope")
		}
		status, err := s.aws.Stacks.Status(ctx, name)
		if err != nil {
			return err
		}
		if status.State != awsx.StackMissing {
			return nil
		}
	case "root", "compute", "background":
		if !strings.HasPrefix(c.Name, s.cfg.PlatformName+"-app-") {
			return fmt.Errorf("refusing resource outside platform namespace")
		}
		if c.Kind == "compute" {
			for _, other := range all {
				if other.AppID == c.AppID && other.Kind == "background" && strings.HasPrefix(other.Name, c.Name+"-release-") {
					state, err := s.aws.Stacks.Status(ctx, other.Name)
					if err != nil {
						return err
					}
					if state.State != awsx.StackMissing {
						return nil
					}
				}
			}
		}
		status, err := s.aws.Stacks.Status(ctx, c.Name)
		if err != nil {
			return err
		}
		if status.State != awsx.StackMissing {
			if status.State == awsx.StackInProgress && strings.HasPrefix(status.Raw, "DELETE_") {
				return nil
			}
			return s.aws.Stacks.Delete(ctx, c.Name)
		}
		if c.Kind == "compute" {
			if err := st.ReleaseCandidatePriority(ctx, c.DeploymentID); err != nil {
				return err
			}
		}
	case "parameters":
		if !strings.HasPrefix(c.Name, s.cfg.SSMAppsRoot+"/") || !strings.HasSuffix(c.Name, "/releases/"+c.DeploymentID) {
			return fmt.Errorf("invalid parameter cleanup scope")
		}
		if err := s.aws.SSM.DeleteByPrefix(ctx, c.Name+"/"); err != nil {
			return err
		}
		names, err := s.aws.SSM.ListNames(ctx, c.Name+"/")
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return nil
		}
	case "function-code":
		parent, alias, ok := strings.Cut(c.Name, "/r")
		if !ok || alias != c.DeploymentID || !strings.HasPrefix(parent, s.cfg.PlatformName+"-app-") {
			return fmt.Errorf("invalid function cleanup scope")
		}
		for _, other := range all {
			if other.DeploymentID == c.DeploymentID && other.Kind == "background" {
				state, err := s.aws.Stacks.Status(ctx, other.Name)
				if err != nil {
					return err
				}
				if state.State != awsx.StackMissing {
					return nil
				}
			}
		}
		cleaner, ok := s.aws.Functions.(interface {
			DeleteRelease(context.Context, string, string) error
			CleanupVersions(context.Context, string, time.Time) error
		})
		if !ok {
			return fmt.Errorf("function cleanup unavailable")
		}
		for _, kind := range []string{"server", "image", "revalidation", "warmer"} {
			if err := cleaner.DeleteRelease(ctx, parent+"-"+kind, "r"+alias); err != nil {
				return err
			}
			if err := cleaner.CleanupVersions(ctx, parent+"-"+kind, time.Now()); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unknown resource kind; resource quarantined")
	}
	return st.SetResourceClaimState(ctx, c.ID, "released", "")
}
