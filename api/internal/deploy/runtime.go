package deploy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"airstrip/api/internal/detect"
	"airstrip/api/internal/domain"
)

// The runtime decision (docs/adr/0001 section 3): a table over the
// framework, chosen at creation, re-checked on every deployment.

// RuntimeChoice is one runtime as the wizard and Settings offer it: whether
// this app can run as it, and if not, why, in plain words.
type RuntimeChoice struct {
	Runtime domain.Runtime `json:"runtime"`
	Label   string         `json:"label"`
	OK      bool           `json:"ok"`
	Reason  string         `json:"reason,omitempty"`
}

// RuntimeChoices is the table for a framework and builder on this platform.
func (s *Service) RuntimeChoices(framework string, builder domain.Builder, kind domain.AppKind, hasCache bool) []RuntimeChoice {
	var out []RuntimeChoice
	for _, rt := range domain.Runtimes {
		ok, why := detect.Supports(rt, detect.Framework(framework), detect.Builder(builder))
		switch {
		case rt != domain.RuntimeContainer && s.aws != nil && !s.cfg.EdgeConfigured():
			ok, why = false, "not available on this platform: the edge is not deployed"
		case rt != domain.RuntimeContainer && kind == domain.AppKindJob:
			ok, why = false, "a scheduled job runs its command as a container"
		case rt != domain.RuntimeContainer && hasCache:
			ok, why = false, "Redis runs inside a server; remove it to change how the app runs"
		}
		out = append(out, RuntimeChoice{Runtime: rt, Label: rt.Label(), OK: ok, Reason: why})
	}
	return out
}

// validateRuntime checks that the app's runtime fits its framework, its
// builder, its kind and its add-ons, and that the platform can run it.
func (s *Service) validateRuntime(app domain.App) error {
	rt := app.Runtime.OrDefault()
	if !rt.Valid() {
		return errors.New("runtime must be static, serverless or container")
	}
	if rt == domain.RuntimeContainer {
		return nil
	}
	if app.Kind == domain.AppKindJob {
		return errors.New("a scheduled job runs as a container")
	}
	if s.aws != nil && !s.cfg.EdgeConfigured() {
		return ErrEdgeUnavailable
	}
	if app.HasCache {
		return errors.New("Redis runs inside a server, so an app with Redis runs as a container; remove Redis first")
	}
	if ok, why := detect.Supports(rt, detect.Framework(app.Framework), detect.Builder(app.Builder)); !ok {
		return fmt.Errorf("this app cannot run as %s: %s", strings.ToLower(rt.Label()), why)
	}
	if rt == domain.RuntimeStatic && app.StaticMode == "" {
		return errors.New("a static site needs a path mode (spa or pages)")
	}
	return nil
}

// applyDetectedRuntime is the per-deployment re-check. The repository's
// runtime is re-detected at the commit being built and remembered (the
// wizard line, the "could run serverless" offer). A change to container
// is applied on the spot and named on the deployment, because leaving it
// would break the app; a change away from container is only offered.
// A runtime the settings file owns is not touched here.
func (s *Service) applyDetectedRuntime(ctx context.Context, app domain.App, d domain.Deployment, fsys fs.FS, fileOwned bool) (domain.App, string, error) {
	plan := detect.Detect(fsys)
	detected := plan.Runtime.OrDefault()
	if detected != app.DetectedRuntime || plan.RuntimeReason != app.RuntimeReason {
		if err := s.store.SetAppDetectedRuntime(ctx, app.ID, detected, plan.RuntimeReason); err != nil {
			return app, "", err
		}
		app.DetectedRuntime, app.RuntimeReason = detected, plan.RuntimeReason
	}
	if fileOwned || app.Runtime.OrDefault() == domain.RuntimeContainer || detected != domain.RuntimeContainer {
		if app.Runtime.OrDefault() == domain.RuntimeStatic && plan.StaticMode != "" && plan.StaticMode != app.StaticMode {
			// The site changed how its paths resolve (a framework switch); follow it.
			app.StaticMode = plan.StaticMode
			if err := s.store.UpdateAppSettings(ctx, app); err != nil {
				return app, "", err
			}
		}
		return app, "", nil
	}
	// The repository now needs a server: move the app, say why, keep the address.
	from := app.Runtime.OrDefault()
	notice := fmt.Sprintf("This app now runs as a container. Deployment #%d found that %s Same address; billed by the hour from now on.", d.Number, lowerFirst(plan.RuntimeReason))
	app.Runtime, app.StaticMode = domain.RuntimeContainer, ""
	if app.Builder == domain.BuilderStatic && plan.Builder != detect.BuilderStatic {
		app.Builder = domain.Builder(plan.Builder)
		app.StartCommand = plan.StartCommand
	}
	if err := s.store.UpdateAppSettings(ctx, app); err != nil {
		return app, "", err
	}
	if err := s.store.SetRuntimeNotice(ctx, app.ID, notice); err != nil {
		return app, "", err
	}
	app.RuntimeNotice = notice
	s.audit(ctx, domain.User{}, "runtime.moved", &app, map[string]any{"from": string(from), "to": "container", "reason": plan.RuntimeReason, "deployment": d.Number})
	// The address moves to the container distribution when this
	// deployment's rollout finishes, not now: until then the old runtime
	// keeps serving.
	return app, "Now runs as a container: " + lowerFirst(plan.RuntimeReason), nil
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// SetRuntime changes how an app runs, from Settings. The change takes
// effect on the next deployment; a live app is redeployed now, and its
// address moves to the new runtime's distribution when that rollout is
// live, so the old runtime keeps serving in between.
func (s *Service) SetRuntime(ctx context.Context, actor domain.User, app domain.App, rt domain.Runtime, staticMode string) (domain.App, error) {
	from := app.Runtime.OrDefault()
	if from == rt.OrDefault() {
		return app, nil
	}
	app.Runtime = rt.OrDefault()
	if app.Runtime == domain.RuntimeStatic {
		if staticMode == "" {
			staticMode = detectedStaticMode(app)
		}
		app.StaticMode = staticMode
	} else {
		app.StaticMode = ""
	}
	if err := s.validateRuntime(app); err != nil {
		return domain.App{}, err
	}
	if err := s.store.UpdateAppSettings(ctx, app); err != nil {
		return domain.App{}, err
	}
	_ = s.store.SetRuntimeNotice(ctx, app.ID, "")
	s.audit(ctx, actor, "runtime.set", &app, map[string]any{"from": string(from), "to": string(app.Runtime)})
	// A different runtime is a different build; the live commit is built again.
	if err := s.rebuildLive(ctx, app, actor.Email, "Change how the app runs: "+strings.ToLower(app.Runtime.Label())); err != nil {
		s.log.Warn("rebuild after runtime change", "app", app.Name, "err", err)
	}
	return s.store.GetAppByID(ctx, app.ID)
}

// detectedStaticMode is the path mode for a static app whose plan did not
// say: single-page frameworks fall back to index.html, everything else
// resolves pages.
func detectedStaticMode(app domain.App) string {
	switch app.Framework {
	case "vite", "create-react-app":
		return domain.StaticModeSPA
	}
	return domain.StaticModePages
}

// DismissRuntimeNotice clears the banner about a forced move.
func (s *Service) DismissRuntimeNotice(ctx context.Context, actor domain.User, app domain.App) error {
	if app.RuntimeNotice == "" {
		return nil
	}
	if err := s.store.SetRuntimeNotice(ctx, app.ID, ""); err != nil {
		return err
	}
	s.audit(ctx, actor, "runtime.notice_dismissed", &app, nil)
	return nil
}

// rebuildLive builds the live commit again (a runtime change is a
// different build, not a redeploy of the same artifact).
func (s *Service) rebuildLive(ctx context.Context, app domain.App, by, message string) error {
	live, err := s.store.LiveDeployment(ctx, app.ID)
	if err != nil {
		return nil
	}
	busy, err := s.store.HasInProgress(ctx, app.ID)
	if err != nil || busy {
		return err
	}
	_, err = s.Trigger(ctx, app, domain.TriggerManual, by, live.CommitSHA, message, "")
	return err
}
