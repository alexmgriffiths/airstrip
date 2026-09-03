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
	"strings"
	"sync/atomic"
	"time"

	"runway/api/internal/awsx"
	"runway/api/internal/config"
	"runway/api/internal/detect"
	"runway/api/internal/domain"
	"runway/api/internal/ghapp"
	"runway/api/internal/notify"
	"runway/api/internal/provision"
	"runway/api/internal/runwayconfig"
	"runway/api/internal/stacktemplate"
	"runway/api/internal/store"
)

var (
	ErrAWSUnavailable = errors.New("deployments are not available: AWS is not configured on this control plane")
	ErrGitHubMissing  = errors.New("the GitHub App is not configured yet; an admin needs to finish setup")
	ErrBusy           = errors.New("a deployment is already in progress for this app")
	// ErrNotAttached: the add-on the request needs is not on this app.
	ErrNotAttached     = errors.New("that add-on is not attached to this app")
	ErrNoImage         = errors.New("that deployment never produced an image")
	ErrRepoNotAllowed  = errors.New("this repository is not on the allowlist; an admin can add it under Admin → Deployable repositories")
	ErrAuthUnavailable = errors.New("sign-in gating is not configured on this platform yet")
	// ErrPublicNeedsAdmin: every web app requires sign-in unless an admin
	// decides otherwise.
	ErrPublicNeedsAdmin   = errors.New("making an app reachable without signing in is an admin action; ask an admin to make it public under Settings → Sign-in")
	ErrRepoAlreadyAllowed = errors.New("this repository is already deployable")
	ErrNotInProgress      = errors.New("that deployment is not in progress")
)

// Provisioner is what deploy needs from the database provisioner.
type Provisioner interface {
	Create(ctx context.Context, app string) (url string, err error)
	Drop(ctx context.Context, app string) error
}

type Service struct {
	cfg   config.Config
	store Store
	gh    GitHub
	aws   *awsx.Clients // nil when AWS is not configured (local dev)
	db    Provisioner   // nil when no admin DB connection is available
	log   *slog.Logger

	authReady atomic.Bool // set once the Dex client exists; false means gating unavailable
	webhook   webhookCache
}

// EnsureAuth prepares sign-in gating: it ensures the shared Dex OAuth client
// ("runway-apps") exists with the current set of app callbacks as its redirect
// URIs. Dex federates to Google, so Google only ever sees Dex's one redirect
// URI. Safe to call on every boot.
func (s *Service) EnsureAuth(ctx context.Context) error {
	if s.aws == nil || s.aws.Auth == nil || !s.cfg.AuthGatingConfigured() {
		s.log.Info("sign-in gating unavailable: dex or google not configured")
		return nil
	}
	uris, err := s.appRedirectURIs(ctx)
	if err != nil {
		return fmt.Errorf("list app callbacks: %w", err)
	}
	if err := s.aws.Auth.EnsureClient(ctx, s.cfg.DexClientID, s.cfg.DexClientSecret, "Runway apps", uris); err != nil {
		return fmt.Errorf("dex client: %w", err)
	}
	s.authReady.Store(true)
	s.log.Info("sign-in gating ready", "issuer", s.cfg.DexIssuer, "clientId", s.cfg.DexClientID, "callbacks", len(uris))
	return nil
}

// AuthGatingAvailable reports whether apps can require sign-in.
func (s *Service) AuthGatingAvailable() bool { return s.authReady.Load() }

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
			uris, err := s.appRedirectURIs(ctx)
			if err != nil {
				s.log.Warn("dex re-sync: list callbacks", "err", err)
				continue
			}
			if err := s.aws.Auth.EnsureClient(ctx, s.cfg.DexClientID, s.cfg.DexClientSecret, "Runway apps", uris); err != nil {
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
	return "https://" + app.Name + "." + s.cfg.BaseDomain
}

func (s *Service) hostname(app domain.App) string  { return app.Name + "." + s.cfg.BaseDomain }
func (s *Service) imageRepo(app domain.App) string { return s.cfg.PlatformName + "/" + app.Name }
func (s *Service) paramPrefix(app domain.App) string {
	return s.cfg.SSMAppsRoot + "/" + app.Name
}
func (s *Service) tokenParam(d domain.Deployment) string { return s.cfg.SSMBuildTokens + "/" + d.ID }
func (s *Service) stackName(app domain.App) string {
	return stacktemplate.StackName(s.cfg.PlatformName, app.Name)
}
func (s *Service) tags(app domain.App) map[string]string {
	return map[string]string{"platform": s.cfg.PlatformName, "stage": s.cfg.Stage, "app": app.Name, "owner": app.OwnerEmail}
}

func (s *Service) audit(ctx context.Context, actor domain.User, action string, app *domain.App, detail map[string]any) {
	ev := domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: action, Detail: detail}
	if actor.ID == "" {
		ev.ActorEmail = "github"
	}
	if app != nil {
		ev.AppID, ev.AppName = app.ID, app.Name
	}
	if err := s.store.Audit(ctx, ev); err != nil {
		s.log.Error("audit write failed", "err", err, "action", action)
	}
}

// --- repos & detection -------------------------------------------------------

// RepoListing is a repository plus whether the allowlist permits it.
type RepoListing struct {
	ghapp.Repo
	Allowed bool
}

func (s *Service) Repos(ctx context.Context) ([]RepoListing, error) {
	if !s.gh.Configured() {
		return nil, ErrGitHubMissing
	}
	inst, err := s.gh.OrgInstallation(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := s.gh.ListRepos(ctx, inst)
	if err != nil {
		return nil, err
	}
	rules, err := s.store.ListAllowlist(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RepoListing, 0, len(repos))
	for _, r := range repos {
		out = append(out, RepoListing{Repo: r, Allowed: domain.RepoAllowed(r.FullName, rules)})
	}
	return out, nil
}

// repoAllowed is the single gate every deploy path goes through.
func (s *Service) repoAllowed(ctx context.Context, fullName string) error {
	rules, err := s.store.ListAllowlist(ctx)
	if err != nil {
		return err
	}
	if !domain.RepoAllowed(fullName, rules) {
		return ErrRepoNotAllowed
	}
	return nil
}

// AllowRequest is a member's ask for a repository to be made deployable,
// read back from the audit log, one per repository, newest first.
type AllowRequest struct {
	Repo  string
	By    string
	Note  string
	At    time.Time
	Count int
}

const allowRequestWindow = 30 * 24 * time.Hour

// RequestRepo records that actor wants a repository allowed and tells the
// admins on Slack when a webhook exists. It is the only thing a member can
// do about a repository that is not on the list.
func (s *Service) RequestRepo(ctx context.Context, actor domain.User, repoID int64, note string) error {
	if !s.gh.Configured() {
		return ErrGitHubMissing
	}
	inst, err := s.gh.OrgInstallation(ctx)
	if err != nil {
		return err
	}
	repo, err := s.gh.GetRepo(ctx, inst, repoID)
	if err != nil {
		return fmt.Errorf("repository not accessible: %w", err)
	}
	if err := s.repoAllowed(ctx, repo.FullName); err == nil {
		return ErrRepoAlreadyAllowed
	} else if !errors.Is(err, ErrRepoNotAllowed) {
		return err
	}
	note = strings.TrimSpace(note)
	if len(note) > 500 {
		note = note[:500]
	}
	s.audit(ctx, actor, "allowlist.request", nil, map[string]any{"repo": repo.FullName, "note": note})
	if url := s.slackWebhook(ctx); url != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := notify.Send(ctx, url, notify.AllowRequest(actor.Email, repo.FullName, note, s.cfg.PublicURL+"/admin")); err != nil {
				s.log.Warn("slack allowlist request failed", "repo", repo.FullName, "err", err)
			}
		}()
	}
	return nil
}

// DismissRequest closes a request without allowing the repository. A newer
// request for the same repository shows up again.
func (s *Service) DismissRequest(ctx context.Context, actor domain.User, repo string) error {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return errors.New("repository is empty")
	}
	s.audit(ctx, actor, "allowlist.dismiss", nil, map[string]any{"repo": repo})
	return nil
}

// AllowRequests lists repositories people asked for in the last 30 days that
// no rule matches yet and nobody dismissed since. Adding a rule that covers
// one makes it disappear.
func (s *Service) AllowRequests(ctx context.Context) ([]AllowRequest, error) {
	events, err := s.store.ListAuditByAction(ctx, "allowlist.request", 200)
	if err != nil {
		return nil, err
	}
	dismissed, err := s.store.ListAuditByAction(ctx, "allowlist.dismiss", 200)
	if err != nil {
		return nil, err
	}
	lastDismiss := map[string]time.Time{}
	for _, ev := range dismissed {
		if repo, _ := ev.Detail["repo"].(string); repo != "" && ev.At.After(lastDismiss[repo]) {
			lastDismiss[repo] = ev.At
		}
	}
	rules, err := s.store.ListAllowlist(ctx)
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-allowRequestWindow)
	byRepo := map[string]*AllowRequest{}
	out := []AllowRequest{}
	for _, ev := range events {
		if ev.At.Before(cutoff) {
			continue
		}
		repo, _ := ev.Detail["repo"].(string)
		if repo == "" || domain.RepoAllowed(repo, rules) || !ev.At.After(lastDismiss[repo]) {
			continue
		}
		if r, ok := byRepo[repo]; ok {
			r.Count++
			continue
		}
		note, _ := ev.Detail["note"].(string)
		out = append(out, AllowRequest{Repo: repo, By: ev.ActorEmail, Note: note, At: ev.At, Count: 1})
		byRepo[repo] = &out[len(out)-1]
	}
	return out, nil
}

// Plan runs detection against a repo's default branch head.
// Plan inspects the repository's default branch: framework detection, then
// the repo's own runway.json (if any) laid over it. The config is returned
// separately so the UI can say what the file set and warn about the rest.
func (s *Service) Plan(ctx context.Context, repoID int64, rootDir string) (detect.Plan, *runwayconfig.Config, ghapp.Head, ghapp.Repo, error) {
	plan, head, repo, fsys, err := s.plan(ctx, repoID, rootDir)
	if err != nil {
		return plan, nil, head, repo, err
	}
	cfg, err := runwayconfig.Load(fsys)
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
		plan.Notes = append(plan.Notes, runwayconfig.FileName+" found; its settings are filled in below.")
	}
	return plan, cfg, head, repo, nil
}

func (s *Service) plan(ctx context.Context, repoID int64, rootDir string) (detect.Plan, ghapp.Head, ghapp.Repo, fs.FS, error) {
	if !s.gh.Configured() {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, ErrGitHubMissing
	}
	inst, err := s.gh.OrgInstallation(ctx)
	if err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	repo, err := s.gh.GetRepo(ctx, inst, repoID)
	if err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	if err := s.repoAllowed(ctx, repo.FullName); err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	head, err := s.gh.BranchHead(ctx, inst, repo.FullName, repo.DefaultBranch)
	if err != nil {
		return detect.Plan{}, ghapp.Head{}, ghapp.Repo{}, nil, err
	}
	fsys, err := s.gh.SnapshotFS(ctx, inst, repo.FullName, head.SHA, rootDir)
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

	// Add-ons and extra jobs at creation (from runway.json or the wizard).
	WantCache            bool
	WantStorage          bool
	StorageRetentionDays int
	Jobs                 []JobInput
}

func (s *Service) CreateApp(ctx context.Context, actor domain.User, in CreateAppInput) (domain.App, error) {
	if !s.gh.Configured() {
		return domain.App{}, ErrGitHubMissing
	}
	if err := domain.ValidAppName(in.Name); err != nil {
		return domain.App{}, err
	}
	inst, err := s.gh.OrgInstallation(ctx)
	if err != nil {
		return domain.App{}, err
	}
	repo, err := s.gh.GetRepo(ctx, inst, in.RepoID)
	if err != nil {
		return domain.App{}, fmt.Errorf("repository not accessible: %w", err)
	}
	if !strings.EqualFold(strings.SplitN(repo.FullName, "/", 2)[0], s.cfg.GitHubOrg) {
		return domain.App{}, fmt.Errorf("only repositories in the %s organization can be deployed", s.cfg.GitHubOrg)
	}
	if err := s.repoAllowed(ctx, repo.FullName); err != nil {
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
	if kind == domain.AppKindWeb {
		switch {
		case in.RequireAuth == nil:
			requireAuth = s.AuthGatingAvailable()
		case *in.RequireAuth:
			requireAuth = true
		case s.AuthGatingAvailable():
			if !actor.IsAdmin() {
				return domain.App{}, ErrPublicNeedsAdmin
			}
			madePublic = true
		}
	}

	app := domain.App{
		Name:           in.Name,
		OwnerID:        actor.ID,
		RepoID:         repo.ID,
		RepoFullName:   repo.FullName,
		InstallationID: inst,
		DefaultBranch:  repo.DefaultBranch,
		Framework:      in.Framework,
		Builder:        in.Builder,
		BuildCommand:   in.BuildCommand,
		StartCommand:   in.StartCommand,
		OutputDir:      in.OutputDir,
		Port:           in.Port,
		HealthPath:     in.HealthPath,
		RootDir:        strings.Trim(in.RootDir, "/"),
		CPU:            in.CPU,
		MemoryMB:       in.MemoryMB,
		Replicas:       in.Replicas,
		RequireAuth:    requireAuth,
		Kind:           kind,
		Status:         domain.AppStatusNew,
	}
	applyDefaults(&app)
	if err := validateApp(app); err != nil {
		return domain.App{}, err
	}
	if app.RequireAuth && !s.AuthGatingAvailable() {
		return domain.App{}, ErrAuthUnavailable
	}
	if err := s.store.CreateApp(ctx, &app); err != nil {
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
	s.audit(ctx, actor, "app.create", &app, map[string]any{"repo": app.RepoFullName, "builder": app.Builder, "requireAuth": app.RequireAuth, "kind": app.Kind})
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

	if s.aws != nil {
		if _, err := s.aws.Images.EnsureRepo(ctx, s.imageRepo(app), s.tags(app)); err != nil {
			s.log.Error("ensure ecr repo", "app", app.Name, "err", err)
			return app, fmt.Errorf("app created but its image repository could not be created: %w", err)
		}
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
	if err := domain.ValidPort(app.Port); err != nil {
		return err
	}
	if err := domain.ValidateSizing(app.CPU, app.MemoryMB, app.Replicas); err != nil {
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
}

func (s *Service) UpdateApp(ctx context.Context, actor domain.User, app domain.App, in UpdateAppInput) (domain.App, error) {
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
	if in.CPU != nil {
		app.CPU = *in.CPU
	}
	if in.MemoryMB != nil {
		app.MemoryMB = *in.MemoryMB
	}
	if in.Replicas != nil {
		app.Replicas = *in.Replicas
	}
	sizeChanged := (in.Replicas != nil && *in.Replicas != app.Replicas) || (in.CPU != nil && *in.CPU != app.CPU) || (in.MemoryMB != nil && *in.MemoryMB != app.MemoryMB)
	authChanged := in.RequireAuth != nil && *in.RequireAuth != app.RequireAuth
	if authChanged && !*in.RequireAuth && !actor.IsAdmin() {
		return domain.App{}, ErrPublicNeedsAdmin
	}
	if in.RequireAuth != nil {
		app.RequireAuth = *in.RequireAuth
	}
	app.RootDir = strings.Trim(app.RootDir, "/")
	applyDefaults(&app)
	if err := validateApp(app); err != nil {
		return domain.App{}, err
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
	if err := s.store.UpdateAppSettings(ctx, app); err != nil {
		return domain.App{}, err
	}
	s.audit(ctx, actor, "app.update", &app, map[string]any{"builder": app.Builder, "cpu": app.CPU, "memoryMb": app.MemoryMB, "replicas": app.Replicas, "port": app.Port, "requireAuth": app.RequireAuth})
	if authChanged && !app.RequireAuth {
		s.audit(ctx, actor, "app.public", &app, map[string]any{"at": "settings"})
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
	_, err = s.Trigger(ctx, app, domain.TriggerManual, by, live.CommitSHA, "Apply environment change", live.ImageURI)
	return err
}

// --- database ----------------------------------------------------------------

func (s *Service) ProvisionDatabase(ctx context.Context, actor domain.User, app domain.App) (domain.App, error) {
	if s.aws == nil || s.db == nil {
		return domain.App{}, ErrAWSUnavailable
	}
	url, err := s.db.Create(ctx, app.Name)
	if err != nil {
		return domain.App{}, err
	}
	if err := s.aws.SSM.PutSecure(ctx, s.paramPrefix(app)+"/DATABASE_URL", url, s.tags(app)); err != nil {
		return domain.App{}, err
	}
	if err := s.store.UpsertEnvVar(ctx, app.ID, "DATABASE_URL", "platform"); err != nil {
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

// DatabaseURL is the app's own connection string, read back from SSM. The
// Database tab connects with it so it can see exactly what the app sees.
func (s *Service) DatabaseURL(ctx context.Context, app domain.App) (string, error) {
	if s.aws == nil {
		return "", ErrAWSUnavailable
	}
	if !app.HasDatabase {
		return "", ErrNotAttached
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
	return stacktemplate.BucketName(s.cfg.PlatformName, app.Name, s.cfg.AWSAccountID), nil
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
	if s.aws == nil {
		return domain.App{}, ErrAWSUnavailable
	}
	if enabled {
		if err := domain.ValidRetention(retentionDays); err != nil {
			return domain.App{}, err
		}
	} else {
		retentionDays = app.StorageRetentionDays
	}
	if app.HasStorage == enabled && app.StorageRetentionDays == retentionDays {
		return app, nil
	}
	wasEnabled, oldRetention := app.HasStorage, app.StorageRetentionDays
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
	if wasEnabled && !enabled && oldRetention != 0 && s.aws.Buckets != nil {
		// The stack update drops the (retained) bucket resource; remove the
		// bucket itself once the rollout no longer references it.
		go func() {
			bucket := stacktemplate.BucketName(s.cfg.PlatformName, app.Name, s.cfg.AWSAccountID)
			if err := s.aws.Buckets.EmptyAndDelete(context.Background(), bucket); err != nil {
				s.log.Warn("delete bucket after storage removal", "bucket", bucket, "err", err)
			}
		}()
	}
	return s.store.GetAppByID(ctx, app.ID)
}

// --- deployments -------------------------------------------------------------

// Trigger creates a deployment. With imageURI set the build is skipped and
// the rollout reuses that image (rollbacks, env changes).
func (s *Service) Trigger(ctx context.Context, app domain.App, trigger domain.Trigger, by, sha, message, imageURI string) (domain.Deployment, error) {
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
		AppID:         app.ID,
		CommitSHA:     sha,
		CommitMessage: message,
		Trigger:       trigger,
		TriggeredBy:   by,
		BuildStatus:   domain.PhasePending,
		RolloutStatus: domain.PhasePending,
		ImageURI:      imageURI,
	}
	if imageURI != "" {
		d.BuildStatus = domain.PhaseSkipped
	}
	if err := s.store.CreateDeployment(ctx, &d); err != nil {
		return domain.Deployment{}, err
	}
	s.log.Info("deployment queued", "app", app.Name, "number", d.Number, "trigger", trigger, "sha", sha)
	return d, nil
}

// DeployHead deploys the current head of the default branch.
func (s *Service) DeployHead(ctx context.Context, actor domain.User, app domain.App) (domain.Deployment, error) {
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
	if target.ImageURI == "" {
		return domain.Deployment{}, ErrNoImage
	}
	d, err := s.Trigger(ctx, app, domain.TriggerRollback, actor.Email, target.CommitSHA, fmt.Sprintf("Rollback to #%d: %s", target.Number, target.CommitMessage), target.ImageURI)
	if err == nil {
		s.audit(ctx, actor, "deploy.rollback", &app, map[string]any{"number": d.Number, "target": target.Number})
	}
	return d, err
}

// HandlePush is the webhook entry point.
func (s *Service) HandlePush(ev ghapp.PushEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	app, err := s.store.GetAppByRepoID(ctx, ev.Repository.ID)
	if errors.Is(err, store.ErrNotFound) {
		return // repo the app can see but nobody deployed
	}
	if err != nil {
		s.log.Error("lookup app for push", "repo", ev.Repository.FullName, "err", err)
		return
	}
	// Keep the record fresh: renames and default-branch changes flow in here.
	if app.RepoFullName != ev.Repository.FullName || app.DefaultBranch != ev.Repository.DefaultBranch {
		_ = s.store.UpdateAppRepo(ctx, app.ID, ev.Repository.FullName, ev.Repository.DefaultBranch)
		app.RepoFullName, app.DefaultBranch = ev.Repository.FullName, ev.Repository.DefaultBranch
	}
	if !ev.IsDefaultBranch() {
		return
	}
	if ev.Installation.ID != 0 && ev.Installation.ID != app.InstallationID {
		app.InstallationID = ev.Installation.ID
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
	group := "/ecs/" + s.cfg.PlatformName + "/" + app.Name
	if since.IsZero() {
		// First load: the newest lines, not the oldest in retention.
		return s.aws.Logs.Latest(ctx, group, "app/", limit)
	}
	return s.aws.Logs.Filter(ctx, group, "app/", since, limit)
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
	group := "/ecs/" + s.cfg.PlatformName + "/" + app.Name
	return s.aws.Logs.Stream(ctx, group, "app/app/"+taskID, limit)
}

// NewProvisioner builds the database provisioner from config: the admin
// secret in AWS, or ADMIN_DATABASE_URL locally.
func NewProvisioner(ctx context.Context, cfg config.Config, aws *awsx.Clients) (Provisioner, error) {
	if cfg.AdminDatabaseURL != "" {
		return provision.New(cfg.AdminDatabaseURL)
	}
	if aws == nil || cfg.DBSecretArn == "" {
		return nil, nil
	}
	sec, err := aws.Secrets.GetJSON(ctx, cfg.DBSecretArn)
	if err != nil {
		return nil, fmt.Errorf("read db admin secret: %w", err)
	}
	return provision.New(provision.AdminURL(sec["username"], sec["password"], cfg.DBHost, cfg.DBPort))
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
