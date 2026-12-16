// Package deploy is the control plane's brain: it turns "create app",
// "push happened", "set env var" and "delete app" into AWS side effects, and
// runs the background worker that drives deployments through build and
// rollout.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/detect"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/features"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/pooler"
	"airstrip/api/internal/provision"
	"airstrip/api/internal/repoconfig"
	"airstrip/api/internal/stacktemplate"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
)

var (
	ErrAWSUnavailable = errors.New("deployments are not available: AWS is not configured on this control plane")
	ErrGitHubMissing  = errors.New("the GitHub App is not configured yet; an operator needs to finish setup")
	ErrBusy           = errors.New("a deployment is already in progress for this app")
	// ErrNotAttached: the add-on the request needs is not on this app.
	ErrNotAttached     = errors.New("that add-on is not attached to this app")
	ErrNoImage         = errors.New("that deployment never produced an image")
	ErrAuthUnavailable = errors.New("sign-in gating is not configured on this platform yet")
	// ErrPublicNeedsAdmin: every web app requires sign-in unless a workspace
	// admin decides otherwise.
	ErrPublicNeedsAdmin = errors.New("making an app reachable without signing in is a workspace admin action; an admin of your workspace can make it public under Settings → Sign-in")
	// ErrNoWorkspace: the caller is not acting in a workspace.
	ErrNoWorkspace   = errors.New("you are not in a workspace; create one or accept an invitation")
	ErrNotInProgress = errors.New("that deployment is not in progress")
	// ErrScanNotBlocked: there is nothing to override on that deployment.
	ErrScanNotBlocked = errors.New("the security scan did not stop that deployment, so there is nothing to override")
	// ErrOverrideNeedsAdmin: deploying a commit the scan stopped is a
	// workspace admin decision, not one every member may take.
	ErrOverrideNeedsAdmin = errors.New("deploying a commit the security scan stopped is a workspace admin action")
	// ErrNoInstallation: the workspace has no GitHub App installation that
	// can see the repository (none attached, all suspended, or the wrong
	// one). Which repositories are deployable is decided on GitHub, when the
	// customer picks what the App may see.
	ErrNoInstallation = errors.New("That repository is not one this workspace's GitHub App installation can see. Add it on GitHub, then try again.")
)

// Provisioner is what deploy needs from the database provisioner.
type Provisioner interface {
	Create(ctx context.Context, app string, tier domain.AppTier) (provision.Credentials, error)
	Drop(ctx context.Context, app string) error
	// EnsurePooler and HasPoolerAuth back the connection pooler: its login
	// and auth table, and whether an app has been enrolled.
	EnsurePooler(ctx context.Context, password string) error
	HasPoolerAuth(ctx context.Context, app string) (bool, error)
	// EnsureTelemetryStore makes the telemetry backend's metadata login and
	// database with the password given and returns its connection string.
	EnsureTelemetryStore(ctx context.Context, platform, password string) (string, error)
	// EnsureLimits re-applies the database limits the app's tier comes with
	// to an existing app role; a no-op when the role does not exist.
	EnsureLimits(ctx context.Context, app string, tier domain.AppTier) error

	// The database guard's levers and its reading of the instance.
	SetConnectionLimit(ctx context.Context, app string, n int) error
	SetReadOnly(ctx context.Context, app string, on bool) error
	TerminateBackends(ctx context.Context, app string) error
	Stats(ctx context.Context) (provision.Stats, error)
}

type Service struct {
	cfg   config.Config
	store Store
	gh    GitHub
	aws   *awsx.Clients // nil when AWS is not configured (local dev)
	db    Provisioner   // nil when no admin DB connection is available
	log   *slog.Logger

	// Gate is the billing gate (internal/billing), asked before an app is
	// created or a deployment starts. nil means no gate: everything passes.
	Gate GateHook

	authReady atomic.Bool // set once the Dex client exists; false means gating unavailable
	webhook   webhookCache

	// ExtraHosts returns the app's active custom domains for its listener
	// rule (the domains package supplies it; nil means none). Kept as a hook
	// so deploy never imports domains.
	ExtraHosts func(ctx context.Context, appID string) ([]string, error)
	// SyncDomainTenants moves an app's custom-domain tenants with it: the
	// distribution its runtime lives on and the origin parameters. nil-safe.
	SyncDomainTenants func(ctx context.Context, app domain.App, distributionID string, params map[string]string) error
	// RemoveDomainTenants deletes an app's custom-domain tenants at the
	// edge when the app is deleted, so the domains can be used again.
	RemoveDomainTenants func(ctx context.Context, appID string) error
}

// ErrNoServer: the app is static files; nothing of it runs to receive this.
var ErrNoServer = errors.New("this app is static files on the CDN: nothing of it runs, so it has no variables, database or storage. Change how it runs under Settings → Build and run to add them")

// ErrRedisNeedsContainer: the sidecar lives in a task.
var ErrRedisNeedsContainer = errors.New("Redis runs inside a server. Switch this app to Container under Settings → Build and run to add it")

// EnsureAuth prepares sign-in gating: it ensures the shared Dex OAuth client
// ({platform}-apps) exists with the current set of app callbacks as its redirect
// URIs. Dex federates to Google, so Google only ever sees Dex's one redirect
// URI. Safe to call on every boot.
func (s *Service) EnsureAuth(ctx context.Context) (err error) {
	ctx, span := telemetry.Tracer().Start(ctx, "EnsureAuth")
	defer func() { telemetry.End(span, err) }()
	if !s.signInGatingOn(ctx) {
		s.warnGatedApps(ctx)
		return nil
	}
	if s.aws == nil || s.aws.Auth == nil || !s.cfg.AuthGatingConfigured() {
		s.log.Info("sign-in gating unavailable: dex or google not configured")
		return nil
	}
	uris, err := s.appRedirectURIs(ctx)
	if err != nil {
		return fmt.Errorf("list app callbacks: %w", err)
	}
	if err := s.aws.Auth.EnsureClient(ctx, s.cfg.DexClientID, s.cfg.DexClientSecret, s.cfg.ProductName+" apps", uris); err != nil {
		return fmt.Errorf("dex client: %w", err)
	}
	s.authReady.Store(true)
	s.log.Info("sign-in gating ready", "issuer", s.cfg.DexIssuer, "clientId", s.cfg.DexClientID, "callbacks", len(uris))
	return nil
}

// AuthGatingAvailable reports whether apps can require sign-in: the
// app-sign-in-gating flag is on and the Dex client exists.
func (s *Service) AuthGatingAvailable() bool {
	return s.signInGatingOn(context.Background()) && s.authReady.Load()
}

// signInGatingOn is the app-sign-in-gating feature flag. Off means every
// app is public: no authenticate-oidc rule, no Dex, and requireAuth is
// forced to false wherever it is set. The gating code itself stays; only the
// flag decides.
func (s *Service) signInGatingOn(ctx context.Context) bool {
	return features.Enabled(ctx, features.AppSignInGating, features.Context{})
}

// warnGatedApps logs, at boot with the flag off, the apps still marked as
// requiring sign-in: each becomes public on its next deployment.
func (s *Service) warnGatedApps(ctx context.Context) {
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		return
	}
	var gated []string
	for _, a := range apps {
		if a.RequireAuth {
			gated = append(gated, a.Slug)
		}
	}
	if len(gated) > 0 {
		s.log.Warn("app-sign-in-gating is off; these apps still require sign-in and become public on their next deployment", "apps", gated)
	} else {
		s.log.Info("app-sign-in-gating is off; apps are public")
	}
}

// SyncAuthLoop periodically re-asserts the shared Dex client. Dex uses
// in-memory storage, so a lone Dex restart (a task replacement, an AZ event)
// drops the client and would break new sign-ins until the control plane next
// booted or an app changed. Re-creating it on a timer closes that gap: a Dex
// restart self-heals within one interval, with no shared storage and no
// two-writer risk. Idempotent; quiet unless it has to act or errors.
func (s *Service) SyncAuthLoop(ctx context.Context, interval time.Duration) {
	if s.aws == nil || s.aws.Auth == nil || !s.cfg.AuthGatingConfigured() {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !s.signInGatingOn(ctx) {
				// Off: nothing to keep in sync. The loop keeps ticking so a
				// flag flip is picked up within one interval.
				s.authReady.Store(false)
				continue
			}
			uris, err := s.appRedirectURIs(ctx)
			if err != nil {
				s.log.Warn("dex re-sync: list callbacks", "err", err)
				continue
			}
			if err := s.aws.Auth.EnsureClient(ctx, s.cfg.DexClientID, s.cfg.DexClientSecret, s.cfg.ProductName+" apps", uris); err != nil {
				s.log.Warn("dex re-sync: ensure client", "err", err)
				continue
			}
			if s.authReady.CompareAndSwap(false, true) {
				s.log.Info("sign-in gating recovered", "clientId", s.cfg.DexClientID)
			}
		}
	}
}

// AuthBrokerRedirectURI is the one redirect URI to register in the Google
// OAuth client, shared by every gated app: Dex's callback.
func (s *Service) AuthBrokerRedirectURI() string {
	if s.cfg.DexIssuer == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.DexIssuer, "/") + "/callback"
}

func (s *Service) callbackURL(app domain.App) string { return s.AppURL(app) + "/oauth2/idpresponse" }

// appRedirectURIs is every app's ALB callback, the redirect-URI list the
// shared Dex client must carry so the ALB's authenticate-oidc handshake for
// any app is accepted.
func (s *Service) appRedirectURIs(ctx context.Context) ([]string, error) {
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		return nil, err
	}
	uris := make([]string, 0, len(apps))
	for _, a := range apps {
		uris = append(uris, s.callbackURL(a))
	}
	return uris, nil
}

// syncAuthClient pushes the current set of app callbacks to the shared Dex
// client. Called after an app is created or deleted so enabling sign-in later
// never races registration. A no-op when gating is not configured.
func (s *Service) syncAuthClient(ctx context.Context) error {
	if !s.AuthGatingAvailable() {
		return nil
	}
	uris, err := s.appRedirectURIs(ctx)
	if err != nil {
		return err
	}
	return s.aws.Auth.SetRedirectURIs(ctx, s.cfg.DexClientID, uris)
}

func New(cfg config.Config, st Store, gh GitHub, aws *awsx.Clients, db Provisioner, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: st, gh: gh, aws: aws, db: db, log: log}
}

// AppURL is where a web app answers; a job app has no address.
func (s *Service) AppURL(app domain.App) string {
	if app.Kind == domain.AppKindJob {
		return ""
	}
	return "https://" + app.Slug + "." + s.cfg.BaseDomain
}

// Everything in AWS is named after the slug, never the display name.
func (s *Service) hostname(app domain.App) string  { return app.Slug + "." + s.cfg.BaseDomain }
func (s *Service) imageRepo(app domain.App) string { return s.cfg.PlatformName + "/" + app.Slug }
func (s *Service) paramPrefix(app domain.App) string {
	return s.cfg.SSMAppsRoot + "/" + app.Slug
}
func (s *Service) tokenParam(d domain.Deployment) string { return s.cfg.SSMBuildTokens + "/" + d.ID }
func (s *Service) stackName(app domain.App) string {
	return stacktemplate.StackName(s.cfg.PlatformName, stacktemplate.ResourceSlug(app.Slug, app.ResourceGeneration))
}
func (s *Service) serviceName(app domain.App) string {
	return s.cfg.PlatformName + "-app-" + stacktemplate.ResourceSlug(app.Slug, app.ResourceGeneration)
}
func (s *Service) logGroup(app domain.App) string {
	return "/ecs/" + s.cfg.PlatformName + "/" + stacktemplate.ResourceSlug(app.Slug, app.ResourceGeneration)
}
func (s *Service) tags(app domain.App) map[string]string {
	return map[string]string{"platform": s.cfg.PlatformName, "stage": s.cfg.Stage, "app": app.Slug, "workspace": app.WorkspaceID, "owner": app.OwnerEmail}
}

// audit writes one row. The workspace is the app's, or the actor's for
// actions without an app.
func (s *Service) audit(ctx context.Context, actor domain.User, action string, app *domain.App, detail map[string]any) {
	ev := domain.AuditEvent{WorkspaceID: actor.WorkspaceID, ActorID: actor.ID, ActorEmail: actor.Email, Action: action, Detail: detail}
	if actor.ID == "" && actor.Email == "" {
		ev.ActorEmail = "github"
	}
	if app != nil {
		ev.AppID, ev.AppName, ev.WorkspaceID = app.ID, app.Name, app.WorkspaceID
	}
	if err := s.store.Audit(ctx, ev); err != nil {
		s.log.Error("audit write failed", "err", err, "action", action)
	}
}

// --- repos & detection -------------------------------------------------------

// RepoListing is a repository and the installation it is reached through.
type RepoListing struct {
	ghapp.Repo
	InstallationID int64
}

// Repos lists what the workspace's installations can see (suspended ones
// skipped): every one of them is deployable. One installation failing to
// answer does not hide the others.
func (s *Service) Repos(ctx context.Context, workspaceID string) ([]RepoListing, error) {
	if !s.gh.Configured() {
		return nil, ErrGitHubMissing
	}
	installs, err := s.activeInstallations(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	var out []RepoListing
	var lastErr error
	seen := map[int64]bool{}
	for _, in := range installs {
		repos, err := s.gh.ListReposFor(ctx, in.ID)
		if err != nil {
			s.log.Warn("list repositories", "installation", in.ID, "account", in.AccountLogin, "err", err)
			lastErr = err
			continue
		}
		for _, r := range repos {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			out = append(out, RepoListing{Repo: r, InstallationID: in.ID})
		}
	}
	if out == nil && lastErr != nil {
		return nil, lastErr
	}
	if out == nil {
		out = []RepoListing{}
	}
	return out, nil
}

// activeInstallations is the workspace's installations minus suspended ones.
func (s *Service) activeInstallations(ctx context.Context, workspaceID string) ([]domain.GitHubInstallation, error) {
	all, err := s.store.ListWorkspaceInstallations(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := all[:0:0]
	for _, in := range all {
		if !in.Suspended {
			out = append(out, in)
		}
	}
	return out, nil
}

// findRepo locates a repository through the workspace's installations and
// returns it with the installation that owns it. ErrNoInstallation when
// none can see it.
func (s *Service) findRepo(ctx context.Context, workspaceID string, repoID int64) (ghapp.Repo, int64, error) {
	installs, err := s.activeInstallations(ctx, workspaceID)
	if err != nil {
		return ghapp.Repo{}, 0, err
	}
	for _, in := range installs {
		repo, err := s.gh.GetRepo(ctx, in.ID, repoID)
		if err == nil {
			return repo, in.ID, nil
		}
		s.log.Debug("repository not visible through installation", "installation", in.ID, "repo", repoID, "err", err)
	}
	return ghapp.Repo{}, 0, ErrNoInstallation
}

// Plan runs detection against a repo's default branch head.
// Plan inspects the repository's default branch: framework detection, then
// the repo's own settings file (if any) laid over it. The config is returned
// separately so the UI can say what the file set and warn about the rest.
func (s *Service) Plan(ctx context.Context, workspaceID string, repoID int64, rootDir string) (detect.Plan, *repoconfig.Config, ghapp.Head, ghapp.Repo, error) {
	plan, head, repo, fsys, err := s.plan(ctx, workspaceID, repoID, rootDir)
	if err != nil {
		return plan, nil, head, repo, err
	}
	cfg, err := repoconfig.Load(fsys, s.cfg.RepoConfigFile())
	if err != nil {
		plan.Notes = append(plan.Notes, err.Error())
		return plan, nil, head, repo, nil
	}
	if cfg != nil {
		if cfg.Builder != nil {
			plan.Builder = detect.Builder(*cfg.Builder)
		}
		if cfg.BuildCommand != nil {
			plan.BuildCommand = *cfg.BuildCommand
		}
		if cfg.StartCommand != nil {
			plan.StartCommand = *cfg.StartCommand
		}
		if cfg.OutputDir != nil {
			plan.OutputDir = *cfg.OutputDir
		}
		if cfg.Port != nil {
			plan.Port = *cfg.Port
		}
		plan.Notes = append(plan.Notes, s.cfg.RepoConfigFile()+" found; its settings are filled in below.")
	}
	return plan, cfg, head, repo, nil
}

func (s *Service) plan(ctx context.Context, workspaceID string, repoID int64, rootDir string) (detect.Plan, ghapp.Head, ghapp.Repo, fs.FS, error) {
	if !s.gh.Configured() {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, ErrGitHubMissing
	}
	repo, inst, err := s.findRepo(ctx, workspaceID, repoID)
	if err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	head, err := s.gh.BranchHead(ctx, inst, repo.FullName, repo.DefaultBranch)
	if err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	fsys, err := s.gh.SnapshotFor(ctx, inst, repo.FullName, head.SHA, rootDir)
	if err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	return detect.Detect(fsys), head, repo, fsys, nil
}

// --- apps --------------------------------------------------------------------

type CreateAppInput struct {
	Name         string
	RepoID       int64
	RootDir      string
	Builder      domain.Builder
	Framework    string
	BuildCommand string
	StartCommand string
	OutputDir    string
	Port         int
	HealthPath   string
	CPU          int
	MemoryMB     int
	Replicas     int
	WantDatabase bool
	// RequireAuth nil means the default: on, whenever sign-in gating is
	// available. An explicit false (a public app) is an admin action.
	RequireAuth *bool

	// Kind job: the start command runs on Schedule and exits; no address.
	Kind           domain.AppKind
	Schedule       string
	TimeoutMinutes int
	// Tier: standard (Fargate Spot, the default when empty) or reliable
	// (on-demand Fargate).
	Tier domain.AppTier

	// Add-ons and extra jobs at creation (from the repo's settings file or the wizard).
	WantCache            bool
	WantStorage          bool
	StorageRetentionDays int
	Jobs                 []JobInput

	// Runtime is how the app runs (docs/adr/0001): the wizard sends the
	// detected one, or the person's choice. Empty means container.
	// StaticMode goes with static (spa | pages).
	Runtime    domain.Runtime
	StaticMode string
	// DetectedRuntime and RuntimeReason are what detection said, kept on
	// the app for the Overview and the "could run serverless" line.
	DetectedRuntime domain.Runtime
	RuntimeReason   string
}

func (s *Service) CreateApp(ctx context.Context, actor domain.User, in CreateAppInput) (domain.App, error) {
	if err := domain.ValidAppName(in.Name); err != nil {
		return domain.App{}, err
	}
	if actor.WorkspaceID == "" {
		return domain.App{}, ErrNoWorkspace
	}
	// The billing gate comes before anything GitHub: a workspace without a
	// card is told so whatever else is or is not set up.
	if err := s.billingCheck(ctx, actor.WorkspaceID); err != nil {
		return domain.App{}, err
	}
	if !s.gh.Configured() {
		return domain.App{}, ErrGitHubMissing
	}
	if in.Tier != "" && !in.Tier.Valid() {
		return domain.App{}, errors.New("tier must be standard or reliable")
	}
	repo, inst, err := s.findRepo(ctx, actor.WorkspaceID, in.RepoID)
	if err != nil {
		return domain.App{}, err
	}
	kind := in.Kind
	if kind == "" {
		kind = domain.AppKindWeb
	}
	if kind != domain.AppKindWeb && kind != domain.AppKindJob {
		return domain.App{}, errors.New("kind must be web or job")
	}
	// A job app's schedule is validated before anything is created, so a
	// typo never leaves a half-made app behind.
	var runJob domain.CronJob
	if kind == domain.AppKindJob {
		runJob = domain.CronJob{Name: domain.JobAppRunName, TimeoutMinutes: defaultJobTimeout, Enabled: true, CreatedBy: actor.Email}
		if err := applyJobInput(&runJob, JobInput{Schedule: in.Schedule, TimeoutMinutes: in.TimeoutMinutes}); err != nil {
			return domain.App{}, err
		}
		in.Replicas = 0
	}
	// Sign-in is on by default. Off is a deliberate, admin-only choice; a
	// member asking for a public app is told who can do that.
	requireAuth := false
	madePublic := false
	if kind == domain.AppKindWeb && !s.signInGatingOn(ctx) {
		// The app-sign-in-gating flag is off: every app is public, nothing
		// for an admin to decide, nothing to audit.
		in.RequireAuth = nil
	}
	if kind == domain.AppKindWeb && s.signInGatingOn(ctx) {
		switch {
		case in.RequireAuth == nil:
			requireAuth = s.AuthGatingAvailable()
		case *in.RequireAuth:
			requireAuth = true
		case s.AuthGatingAvailable():
			if !actor.CanManageWorkspace() {
				return domain.App{}, ErrPublicNeedsAdmin
			}
			madePublic = true
		}
	}

	app := domain.App{
		WorkspaceID:     actor.WorkspaceID,
		Name:            in.Name,
		OwnerID:         actor.ID,
		RepoID:          repo.ID,
		RepoFullName:    repo.FullName,
		InstallationID:  inst,
		DefaultBranch:   repo.DefaultBranch,
		Framework:       in.Framework,
		Builder:         in.Builder,
		BuildCommand:    in.BuildCommand,
		StartCommand:    in.StartCommand,
		OutputDir:       in.OutputDir,
		Port:            in.Port,
		HealthPath:      in.HealthPath,
		RootDir:         strings.Trim(in.RootDir, "/"),
		CPU:             in.CPU,
		MemoryMB:        in.MemoryMB,
		Replicas:        in.Replicas,
		RequireAuth:     requireAuth,
		Kind:            kind,
		Tier:            in.Tier,
		Status:          domain.AppStatusNew,
		Runtime:         in.Runtime.OrDefault(),
		StaticMode:      in.StaticMode,
		DetectedRuntime: in.DetectedRuntime,
		RuntimeReason:   in.RuntimeReason,
		HasCache:        in.WantCache,
	}
	applyDefaults(&app)
	if err := validateApp(app); err != nil {
		return domain.App{}, err
	}
	if err := s.validateRuntime(app); err != nil {
		return domain.App{}, err
	}
	app.HasCache = false
	if in.WantDatabase && !app.Runtime.HasServer() {
		return domain.App{}, ErrNoServer
	}
	if app.RequireAuth && !s.AuthGatingAvailable() {
		return domain.App{}, ErrAuthUnavailable
	}
	// The slug carries four random characters; a collision is astronomically
	// unlikely, but costs nothing to retry.
	for attempt := 0; ; attempt++ {
		app.Slug = domain.NewAppSlug(app.Name)
		err := s.store.CreateApp(ctx, &app)
		if err == nil {
			break
		}
		if errors.Is(err, store.ErrSlugTaken) && attempt < 3 {
			continue
		}
		return domain.App{}, err
	}
	if kind == domain.AppKindJob {
		cs, err := s.cronStore()
		if err != nil {
			return app, err
		}
		runJob.AppID = app.ID
		if err := cs.CreateCronJob(ctx, &runJob); err != nil {
			return app, fmt.Errorf("app created but its schedule could not be saved: %w", err)
		}
		app.Job = &domain.JobSchedule{Schedule: runJob.Schedule, ScheduleExpr: runJob.ScheduleExpr, ScheduleText: runJob.ScheduleText, TimeoutMinutes: runJob.TimeoutMinutes, Enabled: true}
	}
	s.audit(ctx, actor, "app.create", &app, map[string]any{"repo": app.RepoFullName, "slug": app.Slug, "builder": app.Builder, "requireAuth": app.RequireAuth, "kind": app.Kind})
	if madePublic {
		s.audit(ctx, actor, "app.public", &app, map[string]any{"at": "create"})
	}
	// Push this app's callback to the shared Dex client now, whether or not the
	// gate is on yet, so enabling it later is instant. A failure blocks the
	// create only when the user actually asked for sign-in; otherwise it is a
	// warning so the one-click flow is never held up by an unused feature.
	if err := s.syncAuthClient(ctx); err != nil {
		if app.RequireAuth {
			return app, fmt.Errorf("app created but sign-in could not be registered: %w", err)
		}
		s.log.Warn("register auth callback at create", "app", app.Name, "err", err)
	}

	if s.aws != nil && app.Runtime.OrDefault() == domain.RuntimeContainer {
		if _, err := s.aws.Images.EnsureRepo(ctx, s.imageRepo(app), s.tags(app)); err != nil {
			s.log.Error("ensure ecr repo", "app", app.Name, "err", err)
			return app, fmt.Errorf("app created but its image repository could not be created: %w", err)
		}
	}
	// The app's hostname at the edge. Essential for a static or serverless
	// app (nothing else answers its address); a container's tenant can be
	// retried at the next boot.
	if err := s.SyncTenant(ctx, app); err != nil {
		if app.Runtime.OrDefault() != domain.RuntimeContainer {
			return app, fmt.Errorf("app created but its address could not be set up at the edge: %w", err)
		}
		s.log.Warn("tenant at create", "app", app.Name, "err", err)
	}
	if in.WantDatabase {
		if _, err := s.ProvisionDatabase(ctx, actor, app); err != nil {
			s.log.Error("provision database", "app", app.Name, "err", err)
			return app, fmt.Errorf("app created but its database could not be provisioned: %w", err)
		}
		app.HasDatabase = true
	}

	if in.WantCache {
		if err := s.store.SetAppHasCache(ctx, app.ID, true); err != nil {
			return app, fmt.Errorf("app created but Redis could not be added: %w", err)
		}
		app.HasCache = true
	}
	if in.WantStorage {
		days := in.StorageRetentionDays
		if days != 0 && days != 30 && days != 90 && days != 365 {
			days = 90
		}
		if err := s.store.SetAppStorage(ctx, app.ID, true, days); err != nil {
			return app, fmt.Errorf("app created but storage could not be added: %w", err)
		}
		app.HasStorage, app.StorageRetentionDays = true, days
	}
	if len(in.Jobs) > 0 && kind == domain.AppKindWeb {
		cs, err := s.cronStore()
		if err != nil {
			return app, err
		}
		for _, ji := range in.Jobs {
			name := strings.TrimSpace(strings.ToLower(ji.Name))
			if !jobNameRe.MatchString(name) {
				return app, fmt.Errorf("app created, but job %q has a bad name: lowercase letters, digits and dashes, up to 20 characters", ji.Name)
			}
			job := domain.CronJob{AppID: app.ID, Name: name, TimeoutMinutes: defaultJobTimeout, Enabled: true, CreatedBy: actor.Email}
			if err := applyJobInput(&job, ji); err != nil {
				return app, fmt.Errorf("app created, but job %q: %w", name, err)
			}
			if err := cs.CreateCronJob(ctx, &job); err != nil {
				return app, fmt.Errorf("app created, but job %q could not be saved: %w", name, err)
			}
		}
	}

	// First deployment from the branch head.
	head, err := s.gh.BranchHead(ctx, inst, repo.FullName, repo.DefaultBranch)
	if err == nil {
		if _, err := s.Trigger(ctx, app, domain.TriggerManual, actor.Email, head.SHA, head.Message, ""); err != nil {
			s.log.Warn("first deployment not started", "app", app.Name, "err", err)
		}
	}
	return s.store.GetAppByID(ctx, app.ID)
}

func applyDefaults(app *domain.App) {
	// A static site is served by nginx from the run image, which has no
	// runtime for anything else; a start command (often left over from
	// detection of a framework) would replace nginx and never come up.
	if app.Builder == domain.BuilderStatic {
		app.StartCommand = ""
	}
	if app.Port == 0 {
		app.Port = domain.DefaultPort
	}
	if app.HealthPath == "" {
		app.HealthPath = "/"
	}
	if app.CPU == 0 {
		app.CPU = domain.DefaultCPU
	}
	if app.MemoryMB == 0 {
		app.MemoryMB = domain.DefaultMemoryMB
	}
	if app.Replicas == 0 && app.Status == domain.AppStatusNew && app.Kind != domain.AppKindJob {
		app.Replicas = domain.DefaultReplicas
	}
	if app.Kind == domain.AppKindJob {
		// No always-on task and no address, whatever was asked for.
		app.Replicas, app.RequireAuth = 0, false
	}
	if app.Framework == "" {
		app.Framework = "unknown"
	}
	if app.Tier == "" {
		app.Tier = domain.TierStandard
	}
	if app.Runtime == "" || app.Kind == domain.AppKindJob {
		app.Runtime = domain.RuntimeContainer
	}
	if app.Runtime != domain.RuntimeStatic {
		app.StaticMode = ""
	} else if app.StaticMode == "" {
		app.StaticMode = detectedStaticMode(*app)
	}
	if app.Builder != domain.BuilderDockerfile {
		// Buildpack images always listen on 8080; the port field is only
		// meaningful for Dockerfiles.
		app.Port = domain.DefaultPort
	}
}

func validateApp(app domain.App) error {
	if !app.Builder.Valid() {
		return errors.New("builder must be dockerfile, buildpacks or static")
	}
	if !app.Tier.Valid() {
		return errors.New("tier must be standard or reliable")
	}
	if err := domain.ValidPort(app.Port); err != nil {
		return err
	}
	if err := domain.ValidateSizing(app.Tier, app.CPU, app.MemoryMB, app.Replicas); err != nil {
		return err
	}
	if !strings.HasPrefix(app.HealthPath, "/") {
		return errors.New("health path must start with /")
	}
	if strings.Contains(app.RootDir, "..") {
		return errors.New("root dir may not contain ..")
	}
	return nil
}

type UpdateAppInput struct {
	RootDir      *string
	Builder      *domain.Builder
	BuildCommand *string
	StartCommand *string
	OutputDir    *string
	Port         *int
	HealthPath   *string
	CPU          *int
	MemoryMB     *int
	Replicas     *int
	RequireAuth  *bool
	Tier         *domain.AppTier
	// Runtime changes how the app runs; the live commit is built again.
	Runtime    *domain.Runtime
	StaticMode *string
}

func (s *Service) UpdateApp(ctx context.Context, actor domain.User, app domain.App, in UpdateAppInput) (domain.App, error) {
	if in.Runtime != nil && in.Runtime.OrDefault() != app.Runtime.OrDefault() {
		busy, err := s.store.HasInProgress(ctx, app.ID)
		if err != nil {
			return domain.App{}, err
		}
		if busy {
			return domain.App{}, ErrBusy
		}
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&app.RootDir, in.RootDir)
	set(&app.BuildCommand, in.BuildCommand)
	set(&app.StartCommand, in.StartCommand)
	set(&app.OutputDir, in.OutputDir)
	set(&app.HealthPath, in.HealthPath)
	if in.Builder != nil {
		app.Builder = *in.Builder
	}
	if in.Port != nil {
		app.Port = *in.Port
	}
	// Compared before the fields are assigned: comparing after would always
	// be false, and the stack would never be re-rendered (an app set to zero
	// instances would keep serving).
	sizeChanged := (in.Replicas != nil && *in.Replicas != app.Replicas) || (in.CPU != nil && *in.CPU != app.CPU) || (in.MemoryMB != nil && *in.MemoryMB != app.MemoryMB)
	if in.CPU != nil {
		app.CPU = *in.CPU
	}
	if in.MemoryMB != nil {
		app.MemoryMB = *in.MemoryMB
	}
	if in.Replicas != nil {
		app.Replicas = *in.Replicas
	}
	// The tier is the capacity provider the tasks run on; like sizing it
	// takes effect now, through the same live-image redeploy.
	tierChanged := in.Tier != nil && *in.Tier != app.Tier
	if in.Tier != nil {
		app.Tier = *in.Tier
	}
	sizeChanged = sizeChanged || tierChanged
	if !s.signInGatingOn(ctx) {
		// The app-sign-in-gating flag is off: requireAuth is forced off,
		// silently (no admin check, no app.public audit).
		in.RequireAuth = nil
		app.RequireAuth = false
	}
	authChanged := in.RequireAuth != nil && *in.RequireAuth != app.RequireAuth
	if authChanged && !*in.RequireAuth && !actor.CanManageWorkspace() {
		return domain.App{}, ErrPublicNeedsAdmin
	}
	if in.RequireAuth != nil {
		app.RequireAuth = *in.RequireAuth
	}
	app.RootDir = strings.Trim(app.RootDir, "/")
	runtimeChanged := in.Runtime != nil && in.Runtime.OrDefault() != app.Runtime.OrDefault()
	newRuntime, newMode := app.Runtime.OrDefault(), app.StaticMode
	if runtimeChanged {
		newRuntime = in.Runtime.OrDefault()
		newMode = ""
		if in.StaticMode != nil {
			newMode = *in.StaticMode
		}
	}
	applyDefaults(&app)
	if err := validateApp(app); err != nil {
		return domain.App{}, err
	}
	if runtimeChanged {
		probe := app
		probe.Runtime, probe.StaticMode = newRuntime, newMode
		applyDefaults(&probe)
		if err := s.validateRuntime(probe); err != nil {
			return domain.App{}, err
		}
	}
	// Enabling the gate needs gating configured, and re-asserts the callback in
	// case this app predates create-time registration. Disabling leaves the
	// callback in place: only the ALB rule (via redeploy) turns the gate off,
	// and keeping the URL means re-enabling never races Cognito again. The
	// callback is removed for good when the app is deleted.
	if authChanged && app.RequireAuth {
		if !s.AuthGatingAvailable() {
			return domain.App{}, ErrAuthUnavailable
		}
		if err := s.syncAuthClient(ctx); err != nil {
			return domain.App{}, err
		}
	}
	// A tier change moves the database's ceilings with it: the connection
	// cap and the storage a database holds are the tier's, not constants.
	if tierChanged {
		if err := s.checkJobsFitTier(ctx, app); err != nil {
			return domain.App{}, err
		}
	}
	if err := s.store.UpdateAppSettings(ctx, app); err != nil {
		return domain.App{}, err
	}

	s.audit(ctx, actor, "app.update", &app, map[string]any{"builder": app.Builder, "cpu": app.CPU, "memoryMb": app.MemoryMB, "replicas": app.Replicas, "port": app.Port, "requireAuth": app.RequireAuth, "tier": app.Tier})
	if authChanged && !app.RequireAuth {
		s.audit(ctx, actor, "app.public", &app, map[string]any{"at": "settings"})
	}
	if runtimeChanged {
		// A different runtime is a different build; SetRuntime saves,
		// audits, moves the tenant and rebuilds the live commit.
		return s.SetRuntime(ctx, actor, app, newRuntime, newMode)
	}
	// Sign-in and sizing take effect now, not on the next push: zero
	// instances is how an app is switched off, and it must actually stop.
	if authChanged || sizeChanged {
		if err := s.redeployIfLive(ctx, app, actor.Email); err != nil {
			s.log.Warn("redeploy after settings change", "app", app.Name, "err", err)
		}
	}
	return s.store.GetAppByID(ctx, app.ID)
}

// DeleteApp marks the app for deletion; the worker tears everything down.
func (s *Service) DeleteApp(ctx context.Context, actor domain.User, app domain.App) error {
	if app.Status == domain.AppStatusDeleting {
		return nil
	}
	if err := s.store.SetAppStatus(ctx, app.ID, domain.AppStatusDeleting); err != nil {
		return err
	}
	s.audit(ctx, actor, "app.delete", &app, nil)
	if s.aws == nil {
		// Nothing in AWS to tear down.
		return s.store.DeleteApp(ctx, app.ID)
	}
	return s.aws.Stacks.Delete(ctx, s.stackName(app))
}

// --- env vars ----------------------------------------------------------------

func (s *Service) SetEnv(ctx context.Context, actor domain.User, app domain.App, vars map[string]string) error {
	if locker, ok := s.store.(workerLocker); ok {
		return locker.WithWorkerLock(ctx, "env/"+app.ID, func(ctx context.Context) error { return s.setEnvOwned(ctx, actor, app, vars) })
	}
	return s.setEnvOwned(ctx, actor, app, vars)
}
func (s *Service) setEnvOwned(ctx context.Context, actor domain.User, app domain.App, vars map[string]string) error {
	if s.aws == nil {
		return ErrAWSUnavailable
	}
	for k := range vars {
		if err := domain.ValidEnvKey(k); err != nil {
			return err
		}
	}
	for k, v := range vars {
		if err := s.aws.SSM.PutSecure(ctx, s.paramPrefix(app)+"/"+k, v, s.tags(app)); err != nil {
			return fmt.Errorf("store %s: %w", k, err)
		}
		if err := s.store.UpsertEnvVar(ctx, app.ID, k, actor.Email); err != nil {
			return err
		}
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	s.audit(ctx, actor, "env.set", &app, map[string]any{"keys": keys})
	return s.redeployIfLive(ctx, app, actor.Email)
}

func (s *Service) DeleteEnv(ctx context.Context, actor domain.User, app domain.App, key string) error {
	if locker, ok := s.store.(workerLocker); ok {
		return locker.WithWorkerLock(ctx, "env/"+app.ID, func(ctx context.Context) error { return s.deleteEnvOwned(ctx, actor, app, key) })
	}
	return s.deleteEnvOwned(ctx, actor, app, key)
}
func (s *Service) deleteEnvOwned(ctx context.Context, actor domain.User, app domain.App, key string) error {
	if s.aws == nil {
		return ErrAWSUnavailable
	}
	if err := domain.ValidEnvKey(key); err != nil {
		return err
	}
	if err := s.store.DeleteEnvVar(ctx, app.ID, key); err != nil {
		return err
	}
	if err := s.aws.SSM.Delete(ctx, s.paramPrefix(app)+"/"+key); err != nil {
		return err
	}
	s.audit(ctx, actor, "env.delete", &app, map[string]any{"key": key})
	return s.redeployIfLive(ctx, app, actor.Email)
}

// redeployIfLive restarts the running tasks with the same image so they pick
// up changed secrets. The stack template is unchanged, so the worker forces
// a new ECS deployment instead of a CloudFormation update.
func (s *Service) redeployIfLive(ctx context.Context, app domain.App, by string) error {
	return s.redeployLive(ctx, app, by, "Apply environment change")
}

// RedeployApp re-renders a live app's stack with its current image so a
// changed stack input outside this package (a custom domain) takes effect.
// Nothing to do before the first deployment or while one is in flight.
func (s *Service) RedeployApp(ctx context.Context, appID, reason string) error {
	if s.aws == nil {
		return ErrAWSUnavailable
	}
	app, err := s.store.GetAppByID(ctx, appID)
	if err != nil {
		return err
	}
	return s.redeployLive(ctx, app, "platform", reason)
}

func (s *Service) redeployLive(ctx context.Context, app domain.App, by, message string) error {
	live, err := s.store.LiveDeployment(ctx, app.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	busy, err := s.store.HasInProgress(ctx, app.ID)
	if err != nil || busy {
		return err // a running deployment will pick the new values up anyway
	}
	key, err := s.buildKey(ctx, app, live.CommitSHA)
	if err != nil {
		return err
	}
	opts := TriggerOpts{ImageURI: live.ImageURI, Artifact: live.Artifact, BuildKey: live.BuildKey, Runtime: live.Runtime}
	if live.BuildKey != key {
		opts = TriggerOpts{}
	}
	_, err = s.TriggerWith(ctx, app, domain.TriggerManual, by, live.CommitSHA, message, opts)
	return err
}

// --- database ----------------------------------------------------------------

func (s *Service) ProvisionDatabase(ctx context.Context, actor domain.User, app domain.App) (domain.App, error) {
	if s.aws == nil || s.db == nil {
		return domain.App{}, ErrAWSUnavailable
	}
	if !app.Runtime.HasServer() {
		return domain.App{}, ErrNoServer
	}
	creds, err := s.db.Create(ctx, app.Slug, app.Tier)
	if err != nil {
		return domain.App{}, err
	}
	if err := s.writeDatabaseURLs(ctx, app, creds); err != nil {
		return domain.App{}, err
	}
	if err := s.store.SetAppHasDatabase(ctx, app.ID, true); err != nil {
		return domain.App{}, err
	}
	s.audit(ctx, actor, "database.provision", &app, nil)
	app.HasDatabase = true
	if err := s.redeployIfLive(ctx, app, actor.Email); err != nil {
		s.log.Warn("redeploy after database provision", "app", app.Name, "err", err)
	}
	return s.store.GetAppByID(ctx, app.ID)
}

// writeDatabaseURLs parks the app's connection strings in SSM as platform
// variables: DATABASE_URL (through the pooler when there is one) and, with a
// pooler, DATABASE_DIRECT_URL for migrations and the Database tab.
func (s *Service) writeDatabaseURLs(ctx context.Context, app domain.App, creds provision.Credentials) error {
	if err := s.aws.SSM.PutSecure(ctx, s.paramPrefix(app)+"/DATABASE_URL", creds.URL, s.tags(app)); err != nil {
		return err
	}
	if err := s.store.UpsertEnvVar(ctx, app.ID, "DATABASE_URL", "platform"); err != nil {
		return err
	}
	if creds.DirectURL == "" {
		return nil
	}
	if err := s.aws.SSM.PutSecure(ctx, s.paramPrefix(app)+"/DATABASE_DIRECT_URL", creds.DirectURL, s.tags(app)); err != nil {
		return err
	}
	return s.store.UpsertEnvVar(ctx, app.ID, "DATABASE_DIRECT_URL", "platform")
}

// SetupPooler issues the connection pooler's certificate and login into SSM
// when they are still placeholders, makes its login and auth table on the
// instance, and enrolls every database app provisioned before the pooler
// existed by rotating its credentials (which redeploys it). Runs once at
// boot; without a pooler configured it does nothing.
func (s *Service) SetupPooler(ctx context.Context) (err error) {
	if s.cfg.PoolerHost == "" || s.aws == nil || s.db == nil {
		return nil
	}
	ctx, span := telemetry.Tracer().Start(ctx, "SetupPooler")
	defer func() { telemetry.End(span, err) }()
	names := pooler.NamesUnder(s.cfg.SSMPoolerRoot)
	tags := map[string]string{"platform": s.cfg.PlatformName, "stage": s.cfg.Stage}
	material, err := pooler.EnsureMaterial(ctx, s.aws.SSM, names, s.cfg.PlatformName, s.cfg.PoolerHost, tags, s.log)
	if err != nil {
		return fmt.Errorf("pooler material: %w", err)
	}
	if err := s.db.EnsurePooler(ctx, material.AuthPassword); err != nil {
		return fmt.Errorf("pooler login: %w", err)
	}
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		return err
	}
	for _, app := range apps {
		if !app.HasDatabase || app.Status == domain.AppStatusDeleting {
			continue
		}
		ok, err := s.db.HasPoolerAuth(ctx, app.Slug)
		if err != nil {
			s.log.Warn("pooler enrollment check", "app", app.Name, "err", err)
			continue
		}
		if ok {
			continue
		}
		creds, err := s.db.Create(ctx, app.Slug, app.Tier)
		if err != nil {
			s.log.Warn("pooler enrollment", "app", app.Name, "err", err)
			continue
		}
		if err := s.writeDatabaseURLs(ctx, app, creds); err != nil {
			s.log.Warn("pooler enrollment: write urls", "app", app.Name, "err", err)
			continue
		}
		s.audit(ctx, domain.User{Email: "platform"}, "database.pooled", &app, map[string]any{"pooler": s.cfg.PoolerHost})
		if err := s.redeployIfLive(ctx, app, "platform"); err != nil {
			s.log.Warn("redeploy after pooler enrollment", "app", app.Name, "err", err)
		}
		s.log.Info("app enrolled with the pooler", "app", app.Name)
	}
	return nil
}

// SetupTelemetryStore gives the self-hosted telemetry backend its metadata
// database: a login and a database on the platform Postgres, and their
// connection string in SSM for the telemetry stack's task to read. The
// password is the one already in the stored string, so a boot never rotates
// it; a placeholder (the first boot) gets a new one. The root password the
// backend's UI and ingest API use is issued before telemetry starts
// (telemetry.EnsureRootPassword), since the control plane's own exporters
// need it.
func (s *Service) SetupTelemetryStore(ctx context.Context) (err error) {
	if s.cfg.TelemetryHost == "" || s.aws == nil || s.db == nil {
		return nil
	}
	ctx, span := telemetry.Tracer().Start(ctx, "SetupTelemetryStore")
	defer func() { telemetry.End(span, err) }()
	names := telemetry.NamesUnder(s.cfg.SSMTelemetryRoot)
	stored, err := s.aws.SSM.GetSecure(ctx, names.MetaDSN)
	if err != nil && !errors.Is(err, awsx.ErrNotFound) && !strings.Contains(strings.ToLower(err.Error()), "not found") {
		return fmt.Errorf("telemetry metadata string: %w", err)
	}
	password := passwordIn(stored)
	if password == "" {
		if password, err = telemetry.RandomSecret(); err != nil {
			return err
		}
	}
	dsn, err := s.db.EnsureTelemetryStore(ctx, s.cfg.PlatformName, password)
	if err != nil {
		return fmt.Errorf("telemetry metadata database: %w", err)
	}
	if dsn != stored {
		if err := s.aws.SSM.PutSecure(ctx, names.MetaDSN, dsn, map[string]string{"platform": s.cfg.PlatformName, "stage": s.cfg.Stage}); err != nil {
			return fmt.Errorf("store telemetry metadata string: %w", err)
		}
		s.log.Info("telemetry: metadata database ready", "database", provision.TelemetryDB(s.cfg.PlatformName))
	}
	return nil
}

// passwordIn is the password inside a stored connection string, or "" for
// none, a placeholder, or anything that does not parse.
func passwordIn(dsn string) string {
	if dsn == "" || dsn == "PLACEHOLDER" {
		return ""
	}
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return ""
	}
	p, _ := u.User.Password()
	return p
}

// DatabaseURL is the app's own direct connection string, read back from SSM.
// The Database tab connects with it so it sees exactly what the app sees,
// without the pooler in between (its console needs a session of its own).
func (s *Service) DatabaseURL(ctx context.Context, app domain.App) (string, error) {
	if s.aws == nil {
		return "", ErrAWSUnavailable
	}
	if !app.HasDatabase {
		return "", ErrNotAttached
	}
	if direct, err := s.aws.SSM.GetSecure(ctx, s.paramPrefix(app)+"/DATABASE_DIRECT_URL"); err == nil && direct != "" {
		return direct, nil
	}
	url, err := s.aws.SSM.GetSecure(ctx, s.paramPrefix(app)+"/DATABASE_URL")
	if errors.Is(err, awsx.ErrNotFound) {
		return "", ErrNotAttached
	}
	return url, err
}

// Bucket is the app's bucket name, or ErrNotAttached without storage.
func (s *Service) Bucket(app domain.App) (string, error) {
	if s.aws == nil {
		return "", ErrAWSUnavailable
	}
	if !app.HasStorage {
		return "", ErrNotAttached
	}
	return stacktemplate.BucketName(s.cfg.PlatformName, app.Slug, s.cfg.AWSAccountID), nil
}

// Objects exposes the S3 object client for the Storage tab.
func (s *Service) Objects() awsx.Objects {
	if s.aws == nil {
		return nil
	}
	return s.aws.Objects
}

// Audit lets handlers record actions that happen outside the service.
func (s *Service) Audit(ctx context.Context, actor domain.User, action string, app *domain.App, detail map[string]any) {
	s.audit(ctx, actor, action, app, detail)
}

// FlushCache empties Redis. The sidecar has no persistence and lives inside
// the app's task, so a rolling restart with the same image is the flush.
func (s *Service) FlushCache(ctx context.Context, actor domain.User, app domain.App) (domain.Deployment, error) {
	if s.aws == nil {
		return domain.Deployment{}, ErrAWSUnavailable
	}
	if !app.HasCache {
		return domain.Deployment{}, ErrNotAttached
	}
	live, err := s.store.LiveDeployment(ctx, app.ID)
	if errors.Is(err, store.ErrNotFound) {
		return domain.Deployment{}, ErrNoImage
	}
	if err != nil {
		return domain.Deployment{}, err
	}
	d, err := s.Trigger(ctx, app, domain.TriggerManual, actor.Email, live.CommitSHA, "Flush Redis (restart)", live.ImageURI)
	if err != nil {
		return domain.Deployment{}, err
	}
	s.audit(ctx, actor, "cache.flush", &app, map[string]any{"deployment": d.Number})
	return d, nil
}

// --- cache -------------------------------------------------------------------

// SetCache turns the Redis sidecar on or off and redeploys so the task
// definition changes. REDIS_URL is set by the template, not SSM.
func (s *Service) SetCache(ctx context.Context, actor domain.User, app domain.App, enabled bool) (domain.App, error) {
	if s.aws == nil {
		return domain.App{}, ErrAWSUnavailable
	}
	if app.HasCache == enabled {
		return app, nil
	}
	if enabled && app.Runtime.OrDefault() != domain.RuntimeContainer {
		return domain.App{}, ErrRedisNeedsContainer
	}
	if err := s.store.SetAppHasCache(ctx, app.ID, enabled); err != nil {
		return domain.App{}, err
	}
	action := "cache.enable"
	if !enabled {
		action = "cache.disable"
	}
	s.audit(ctx, actor, action, &app, nil)
	app.HasCache = enabled
	if err := s.redeployIfLive(ctx, app, actor.Email); err != nil {
		s.log.Warn("redeploy after cache change", "app", app.Name, "err", err)
	}
	return s.store.GetAppByID(ctx, app.ID)
}

// --- storage -----------------------------------------------------------------

// SetStorage adds (or re-configures) or removes the app's private bucket.
// The bucket itself is created by the app's stack; on removal it is retained
// by CloudFormation and deleted here unless retention is "forever".
func (s *Service) SetStorage(ctx context.Context, actor domain.User, app domain.App, enabled bool, retentionDays int) (domain.App, error) {
	var updated domain.App
	err := s.withAppLock(ctx, app.ID, func(ctx context.Context) error {
		fresh, err := s.store.GetAppByID(ctx, app.ID)
		if err != nil {
			return err
		}
		updated, err = s.setStorageOwned(ctx, actor, fresh, enabled, retentionDays)
		return err
	})
	return updated, err
}
func (s *Service) setStorageOwned(ctx context.Context, actor domain.User, app domain.App, enabled bool, retentionDays int) (domain.App, error) {
	if s.aws == nil {
		return domain.App{}, ErrAWSUnavailable
	}
	if enabled {
		if !app.Runtime.HasServer() {
			return domain.App{}, ErrNoServer
		}
		if err := domain.ValidRetention(retentionDays); err != nil {
			return domain.App{}, err
		}
	} else {
		retentionDays = app.StorageRetentionDays
	}
	if app.HasStorage == enabled && app.StorageRetentionDays == retentionDays {
		return app, nil
	}
	wasEnabled := app.HasStorage
	if err := s.store.SetAppStorage(ctx, app.ID, enabled, retentionDays); err != nil {
		return domain.App{}, err
	}
	action := "storage.enable"
	if !enabled {
		action = "storage.disable"
	} else if wasEnabled {
		action = "storage.retention"
	}
	s.audit(ctx, actor, action, &app, map[string]any{"retentionDays": retentionDays})
	app.HasStorage, app.StorageRetentionDays = enabled, retentionDays
	if err := s.redeployIfLive(ctx, app, actor.Email); err != nil {
		s.log.Warn("redeploy after storage change", "app", app.Name, "err", err)
	}
	// Data outlives a settings request. The stable stack retains its bucket;
	// deleting it before replacement health would break the prior release.
	// Explicit app deletion continues to honor the selected retention policy.
	return s.store.GetAppByID(ctx, app.ID)
}

// --- deployments -------------------------------------------------------------

// TriggerOpts are the extras only a few callers set.
type TriggerOpts struct {
	BuildKey string
	Runtime  domain.Runtime
	// ImageURI skips the build and rolls out that image.
	ImageURI string
	// Artifact skips the build and publishes those files (static and
	// serverless apps: the {slug}/{sha} prefix in the sites bucket).
	Artifact string
	// ScanWarnOnly demotes those classes of scan finding to "warn" for this
	// one build. It never changes the workspace's setting.
	ScanWarnOnly []domain.ScanClass
}

// Trigger creates a deployment. With imageURI set the build is skipped and
// the rollout reuses that image (rollbacks, env changes).
func (s *Service) Trigger(ctx context.Context, app domain.App, trigger domain.Trigger, by, sha, message, imageURI string) (domain.Deployment, error) {
	return s.TriggerWith(ctx, app, trigger, by, sha, message, TriggerOpts{ImageURI: imageURI})
}

// TriggerWith is Trigger with the extras.
func (s *Service) TriggerWith(ctx context.Context, app domain.App, trigger domain.Trigger, by, sha, message string, opts TriggerOpts) (domain.Deployment, error) {
	imageURI := opts.ImageURI
	if s.aws == nil {
		return domain.Deployment{}, ErrAWSUnavailable
	}
	if app.Status == domain.AppStatusDeleting {
		return domain.Deployment{}, errors.New("app is being deleted")
	}
	busy, err := s.store.HasInProgress(ctx, app.ID)
	if err != nil {
		return domain.Deployment{}, err
	}
	if busy {
		return domain.Deployment{}, ErrBusy
	}
	d := domain.Deployment{
		Execution:     domain.Execution{BuildKey: opts.BuildKey, Runtime: opts.Runtime},
		AppID:         app.ID,
		CommitSHA:     sha,
		CommitMessage: message,
		Trigger:       trigger,
		TriggeredBy:   by,
		BuildStatus:   domain.PhasePending,
		RolloutStatus: domain.PhasePending,
		ImageURI:      imageURI,
		Artifact:      opts.Artifact,
		ScanWarnOnly:  opts.ScanWarnOnly,
	}
	if imageURI != "" || opts.Artifact != "" {
		d.BuildStatus = domain.PhaseSkipped
	}
	if err := s.store.CreateDeployment(ctx, &d); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return domain.Deployment{}, ErrBusy
		}
		return domain.Deployment{}, err
	}
	s.log.Info("deployment queued", "app", app.Name, "number", d.Number, "trigger", trigger, "sha", sha)
	return d, nil
}

// DeployHead deploys the current head of the default branch.
func (s *Service) DeployHead(ctx context.Context, actor domain.User, app domain.App) (domain.Deployment, error) {
	if err := s.billingCheck(ctx, app.WorkspaceID); err != nil {
		return domain.Deployment{}, err
	}
	if !s.gh.Configured() {
		return domain.Deployment{}, ErrGitHubMissing
	}
	head, err := s.gh.BranchHead(ctx, app.InstallationID, app.RepoFullName, app.DefaultBranch)
	if err != nil {
		return domain.Deployment{}, fmt.Errorf("read branch head: %w", err)
	}
	d, err := s.Trigger(ctx, app, domain.TriggerManual, actor.Email, head.SHA, head.Message, "")
	if err == nil {
		s.audit(ctx, actor, "deploy.manual", &app, map[string]any{"number": d.Number, "sha": head.SHA})
	}
	return d, err
}

// Rollback redeploys a previous deployment's image.
func (s *Service) Rollback(ctx context.Context, actor domain.User, app domain.App, target domain.Deployment) (domain.Deployment, error) {
	if target.ImageURI == "" && target.Artifact == "" {
		return domain.Deployment{}, ErrNoImage
	}
	// A rollback must match the app's runtime: an image cannot be published
	// as files and files cannot run as a container. Across a runtime change
	// the commit is built again for the new one.
	opts := TriggerOpts{ImageURI: target.ImageURI, Artifact: target.Artifact, BuildKey: target.BuildKey, Runtime: target.Runtime}
	if (app.Runtime.OrDefault() == domain.RuntimeContainer) != (target.ImageURI != "") {
		opts = TriggerOpts{}
	}
	d, err := s.TriggerWith(ctx, app, domain.TriggerRollback, actor.Email, target.CommitSHA, fmt.Sprintf("Rollback to #%d: %s", target.Number, target.CommitMessage), opts)
	if err == nil {
		s.audit(ctx, actor, "deploy.rollback", &app, map[string]any{"number": d.Number, "target": target.Number})
	}
	return d, err
}

// OverrideScan deploys a commit the security scan stopped. It builds the
// same commit again with the class that stopped it demoted to "warn" for
// that build only; the workspace's setting is untouched, and nothing is
// added to the operators' allow list (a secret never goes on one). Only a
// workspace admin or owner may do this.
func (s *Service) OverrideScan(ctx context.Context, actor domain.User, app domain.App, target domain.Deployment) (domain.Deployment, error) {
	if !actor.CanManageWorkspace() {
		return domain.Deployment{}, ErrOverrideNeedsAdmin
	}
	classes := domain.ScanClasses(string(target.ScanBlocked))
	if len(classes) == 0 {
		return domain.Deployment{}, ErrScanNotBlocked
	}
	if err := s.billingCheck(ctx, app.WorkspaceID); err != nil {
		return domain.Deployment{}, err
	}
	message := target.CommitMessage
	if message == "" {
		message = fmt.Sprintf("Deploy #%d anyway", target.Number)
	}
	d, err := s.TriggerWith(ctx, app, domain.TriggerManual, actor.Email, target.CommitSHA, message, TriggerOpts{ScanWarnOnly: classes})
	if err != nil {
		return domain.Deployment{}, err
	}
	names := make([]string, 0, len(classes))
	for _, c := range classes {
		names = append(names, string(c))
	}
	s.audit(ctx, actor, "scan.override", &app, map[string]any{"number": d.Number, "target": target.Number, "classes": names})
	s.log.Warn("security scan overridden", "app", app.Name, "deployment", d.Number, "target", target.Number, "classes", names, "actor", actor.Email)
	return d, nil
}

// HandlePush is the webhook entry point. The push names the installation
// it came through, and that installation belongs to one workspace: only
// that workspace's apps backed by the repository deploy (an app that does
// not know its installation yet learns it here). A payload without an
// installation, which GitHub does not send for an App, falls back to every
// app backed by the repository.
func (s *Service) HandlePush(ev ghapp.PushEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var apps []domain.App
	var err error
	if ev.Installation.ID != 0 {
		apps, err = s.store.ListAppsForPush(ctx, ev.Repository.ID, ev.Installation.ID)
	} else {
		apps, err = s.store.ListAppsByRepoID(ctx, ev.Repository.ID)
	}
	if err != nil {
		s.log.Error("lookup apps for push", "repo", ev.Repository.FullName, "err", err)
		return
	}
	for _, app := range apps {
		s.handlePush(ctx, app, ev)
	}
}

func (s *Service) handlePush(ctx context.Context, app domain.App, ev ghapp.PushEvent) {
	// Keep the record fresh: renames and default-branch changes flow in here.
	if app.RepoFullName != ev.Repository.FullName || app.DefaultBranch != ev.Repository.DefaultBranch {
		_ = s.store.UpdateAppRepo(ctx, app.ID, ev.Repository.FullName, ev.Repository.DefaultBranch)
		app.RepoFullName, app.DefaultBranch = ev.Repository.FullName, ev.Repository.DefaultBranch
	}
	if !ev.IsDefaultBranch() {
		return
	}
	if ev.Installation.ID != 0 && ev.Installation.ID != app.InstallationID {
		if app.InstallationID == 0 {
			if err := s.store.SetAppInstallation(ctx, app.ID, ev.Installation.ID); err != nil {
				s.log.Warn("record app installation", "app", app.Name, "err", err)
			}
		}
		app.InstallationID = ev.Installation.ID
	}
	if s.pushBlocked(ctx, app, ev.After, ghappFirstLine(ev.HeadCommit.Message)) {
		return
	}
	d, err := s.Trigger(ctx, app, domain.TriggerPush, "github", ev.After, ghappFirstLine(ev.HeadCommit.Message), "")
	if errors.Is(err, ErrBusy) {
		s.pushWhileBusy(ctx, app, ev.After, ghappFirstLine(ev.HeadCommit.Message))
		return
	}
	if err != nil {
		s.log.Error("trigger from push", "app", app.Name, "err", err)
		return
	}
	s.audit(ctx, domain.User{}, "deploy.push", &app, map[string]any{"number": d.Number, "sha": ev.After})
}

// pushWhileBusy decides what a push means while a deployment is running.
// During a build the newer commit wins: the build is cancelled and the new
// commit deploys now. During a rollout the push waits and deploys as soon as
// the rollout ends, so nothing is ever dropped.
func (s *Service) pushWhileBusy(ctx context.Context, app domain.App, sha, message string) {
	cur, ok := s.inProgress(ctx, app.ID)
	if ok && (cur.BuildStatus == domain.PhasePending || cur.BuildStatus == domain.PhaseRunning) {
		if err := s.cancel(ctx, app, cur, "Superseded by a newer push ("+shortSHA(sha)+")", "deploy.superseded", domain.User{}); err != nil {
			s.log.Error("supersede build", "app", app.Name, "err", err)
			return
		}
		d, err := s.Trigger(ctx, app, domain.TriggerPush, "github", sha, message, "")
		if err != nil {
			s.log.Error("trigger after supersede", "app", app.Name, "err", err)
			return
		}
		s.audit(ctx, domain.User{}, "deploy.push", &app, map[string]any{"number": d.Number, "sha": sha, "superseded": cur.Number})
		return
	}
	if err := s.store.SetPendingPush(ctx, app.ID, sha, message); err != nil {
		s.log.Error("queue push", "app", app.Name, "err", err)
		return
	}
	s.log.Info("push queued behind the current rollout", "app", app.Name, "sha", sha)
	s.audit(ctx, domain.User{}, "deploy.push_queued", &app, map[string]any{"sha": sha})
}

// inProgress is the app's running deployment, if any.
func (s *Service) inProgress(ctx context.Context, appID string) (domain.Deployment, bool) {
	deps, err := s.store.ListInProgress(ctx)
	if err != nil {
		return domain.Deployment{}, false
	}
	for _, d := range deps {
		if d.AppID == appID {
			return d, true
		}
	}
	return domain.Deployment{}, false
}

// Cancel stops a deployment where it is: a running build is stopped; a
// first creation still rolling out has its half-made stack deleted; an
// update rolling out is rolled back by CloudFormation while the previous
// version keeps serving.
func (s *Service) Cancel(ctx context.Context, actor domain.User, app domain.App, d domain.Deployment) (domain.Deployment, error) {
	if !d.InProgress() {
		return domain.Deployment{}, ErrNotInProgress
	}
	if err := s.cancel(ctx, app, d, "Cancelled by "+actor.Email, "deploy.cancel", actor); err != nil {
		return domain.Deployment{}, err
	}
	return s.store.GetDeploymentByID(ctx, d.ID)
}

func (s *Service) cancel(ctx context.Context, app domain.App, d domain.Deployment, reason, action string, actor domain.User) error {
	return s.withAppLock(ctx, app.ID, func(work context.Context) error {
		current, err := s.store.GetDeploymentByID(work, d.ID)
		if err != nil {
			return err
		}
		if !current.InProgress() {
			return ErrNotInProgress
		}
		return s.cancelOwned(work, app, current, reason, action, actor)
	})
}
func (s *Service) cancelOwned(ctx context.Context, app domain.App, d domain.Deployment, reason, action string, actor domain.User) error {
	if s.aws == nil {
		return ErrAWSUnavailable
	}
	switch {
	case d.BuildStatus == domain.PhaseRunning && d.BuildID != "":
		if err := s.aws.Build.Stop(ctx, d.BuildID); err != nil {
			s.log.Warn("stop build", "app", app.Name, "build", d.BuildID, "err", err)
		}
		reason += "; the build was stopped"
	case d.RolloutStatus == domain.PhaseRunning:
		if d.GenerationPlanned {
			s.audit(ctx, actor, action, &app, map[string]any{"number": d.Number, "reason": reason})
			return s.fail(ctx, d, reason)
		}
		if d.RolloutDriver == "ecs" || d.RolloutDriver == "ecs-cancel" {
			if d.PreviousTaskDefinition == "" {
				return errors.New("previous task definition is unavailable")
			}
			d.RolloutDriver, d.CancelReason = "ecs-cancel", reason
			d.StackEvent = "Cancelling; restoring the previous version"
			if err := s.store.UpdateDeployment(ctx, d); err != nil {
				return err
			}
			// The worker retries this operation and holds admission until ECS
			// reports the previous revision healthy again.
			s.audit(ctx, actor, action, &app, map[string]any{"number": d.Number, "reason": reason})
			return s.pollService(ctx, app, d)
		}
		if app.Status == domain.AppStatusNew {
			if err := s.aws.Stacks.Delete(ctx, s.stackName(app)); err != nil {
				return fmt.Errorf("cancel creation: %w", err)
			}
			reason += "; the half-made stack is being removed"
		} else {
			if err := s.aws.Stacks.CancelUpdate(ctx, s.stackName(app)); err != nil {
				s.log.Warn("cancel stack update", "app", app.Name, "err", err)
			}
			reason += "; CloudFormation is rolling back to the previous version, which keeps serving"
		}
	}
	s.audit(ctx, actor, action, &app, map[string]any{"number": d.Number, "reason": reason})
	return s.fail(ctx, d, reason)
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func ghappFirstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// --- logs --------------------------------------------------------------------

func (s *Service) BuildLogs(ctx context.Context, d domain.Deployment) ([]awsx.LogLine, error) {
	if s.aws == nil || d.BuildID == "" {
		return nil, nil
	}
	res, err := s.aws.Build.Get(ctx, d.BuildID)
	if err != nil || res.LogStream == "" {
		return nil, err
	}
	return s.aws.Logs.Stream(ctx, res.LogGroup, res.LogStream, 2000)
}

func (s *Service) RuntimeLogs(ctx context.Context, app domain.App, since time.Time, limit int) ([]awsx.LogLine, error) {
	if s.aws == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	switch app.Runtime.OrDefault() {
	case domain.RuntimeStatic:
		return s.edgeAccessLogs(ctx, app, since, limit)
	case domain.RuntimeServerless:
		group := "/aws/lambda/" + s.functionName(app, "server")
		if since.IsZero() {
			return s.aws.Logs.Latest(ctx, group, "", limit)
		}
		return s.aws.Logs.Filter(ctx, group, "", since, limit)
	}
	group := s.logGroup(app)
	if since.IsZero() {
		// First load: the newest lines, not the oldest in retention.
		return s.aws.Logs.Latest(ctx, group, "app/", limit)
	}
	return s.aws.Logs.Filter(ctx, group, "app/", since, limit)
}

// edgeAccessLogs are a static site's requests as the CDN logged them: the
// only log a site that runs nothing has. One Logs Insights query over the
// CDN's access log group, filtered to the app's hostnames.
func (s *Service) edgeAccessLogs(ctx context.Context, app domain.App, since time.Time, limit int) ([]awsx.LogLine, error) {
	if s.cfg.CDNLogGroup == "" || s.aws.Egress == nil {
		return nil, nil
	}
	end := time.Now()
	start := since
	if start.IsZero() {
		start = end.Add(-24 * time.Hour)
	}
	hosts := []string{s.hostname(app)}
	if s.ExtraHosts != nil {
		if extra, err := s.ExtraHosts(ctx, app.ID); err == nil {
			hosts = append(hosts, extra...)
		}
	}
	quoted := make([]string, 0, len(hosts))
	for _, h := range hosts {
		quoted = append(quoted, `"`+strings.ToLower(h)+`"`)
	}
	query := fmt.Sprintf(`fields @timestamp, cs-method, cs-uri-stem, sc-status, time-taken, x-edge-result-type, c-ip
		| filter x-host-header in [%s]
		| sort @timestamp asc
		| limit %d`, strings.Join(quoted, ", "), limit)
	rows, err := s.aws.Egress.Query(ctx, s.cfg.CDNLogGroup, query, start, end, int32(limit))
	if err != nil {
		return nil, err
	}
	out := make([]awsx.LogLine, 0, len(rows))
	for _, r := range rows {
		ts, _ := time.Parse("2006-01-02 15:04:05.000", r["@timestamp"])
		if ts.IsZero() {
			ts = end
		}
		if !since.IsZero() && !ts.After(since) {
			continue
		}
		out = append(out, awsx.LogLine{Time: ts, Message: fmt.Sprintf("%s %s %s %s ms %s", r["cs-method"], r["cs-uri-stem"], r["sc-status"], secondsToMs(r["time-taken"]), strings.ToLower(r["x-edge-result-type"]))})
	}
	return out, nil
}

func secondsToMs(v string) string {
	var f float64
	if _, err := fmt.Sscanf(v, "%g", &f); err != nil {
		return "?"
	}
	return fmt.Sprintf("%.0f", f*1000)
}

// TaskLogs returns one task's output: a scheduled job run, or one replica of
// the service. Streams are named app/app/{taskId} by the task definition.
func (s *Service) TaskLogs(ctx context.Context, app domain.App, taskID string, limit int) ([]awsx.LogLine, error) {
	if s.aws == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	return s.aws.Logs.Stream(ctx, s.logGroup(app), "app/app/"+taskID, limit)
}

// ReconcileDatabaseLimits re-applies the per-app database limits to every
// app that has a database, so a change reaches apps provisioned under the
// old values. Runs once at boot; failures are logged, not fatal.
func (s *Service) ReconcileDatabaseLimits(ctx context.Context) {
	if s.db == nil {
		return
	}
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		s.log.Warn("database limits: list apps", "err", err)
		return
	}
	n := 0
	for _, app := range apps {
		if !app.HasDatabase || app.Status == domain.AppStatusDeleting {
			continue
		}
		if live, err := s.store.LiveDeployment(ctx, app.ID); err == nil && live.RolloutApp != nil {
			app.Tier = live.RolloutApp.Tier
		}
		if err := s.db.EnsureLimits(ctx, app.Slug, app.Tier); err != nil {
			s.log.Warn("database limits", "app", app.Name, "err", err)
			continue
		}
		n++
	}
	if n > 0 {
		s.log.Info("database limits applied", "apps", n)
	}
}

// NewProvisioner builds the database provisioner from config: the admin
// secret in AWS, or ADMIN_DATABASE_URL locally.
func NewProvisioner(ctx context.Context, cfg config.Config, aws *awsx.Clients) (Provisioner, error) {
	var p *provision.Postgres
	var err error
	switch {
	case cfg.AdminDatabaseURL != "":
		p, err = provision.New(cfg.AdminDatabaseURL)
	case aws == nil || cfg.DBSecretArn == "":
		return nil, nil
	default:
		sec, serr := aws.Secrets.GetJSON(ctx, cfg.DBSecretArn)
		if serr != nil {
			return nil, fmt.Errorf("read db admin secret: %w", serr)
		}
		p, err = provision.New(provision.AdminURL(sec["username"], sec["password"], cfg.DBHost, cfg.DBPort))
	}
	if err != nil {
		return nil, err
	}
	if cfg.PoolerHost != "" {
		p = p.WithPooler(cfg.PoolerHost, cfg.PoolerPort, cfg.PlatformName)
	}
	return p, nil
}

// ControlPlaneDatabaseURL resolves the control plane's own connection string.
func ControlPlaneDatabaseURL(ctx context.Context, cfg config.Config, aws *awsx.Clients) (string, error) {
	if cfg.DatabaseURL != "" {
		return cfg.DatabaseURL, nil
	}
	if aws == nil || cfg.DBSecretArn == "" {
		return "", errors.New("DATABASE_URL or DB_SECRET_ARN is required")
	}
	sec, err := aws.Secrets.GetJSON(ctx, cfg.DBSecretArn)
	if err != nil {
		return "", fmt.Errorf("read db admin secret: %w", err)
	}
	u := provision.AdminURL(sec["username"], sec["password"], cfg.DBHost, cfg.DBPort)
	return strings.Replace(u, "/postgres?", "/"+cfg.DBName+"?", 1), nil
}
