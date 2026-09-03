package deploy

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"runway/api/internal/awsx"
	"runway/api/internal/config"
	"runway/api/internal/domain"
	"runway/api/internal/ghapp"
	"runway/api/internal/store"
)

// --- fakes -------------------------------------------------------------------

type fakeStore struct {
	mu    sync.Mutex
	apps  map[string]domain.App
	deps  map[string]domain.Deployment
	env   map[string][]domain.EnvVar
	audit []domain.AuditEvent
	allow []domain.AllowRule
	jobs  []domain.CronJob
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		apps: map[string]domain.App{}, deps: map[string]domain.Deployment{}, env: map[string][]domain.EnvVar{},
		allow: []domain.AllowRule{{Pattern: "demo"}},
	}
}

func (f *fakeStore) GetAppByID(_ context.Context, id string) (domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.apps[id]
	if !ok {
		return domain.App{}, store.ErrNotFound
	}
	return a, nil
}
func (f *fakeStore) GetAppByRepoID(_ context.Context, repoID int64) (domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.apps {
		if a.RepoID == repoID {
			return a, nil
		}
	}
	return domain.App{}, store.ErrNotFound
}
func (f *fakeStore) CreateApp(_ context.Context, a *domain.App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a.ID == "" {
		a.ID = "app-" + a.Name
	}
	a.RulePriority = 100 + len(f.apps)
	f.apps[a.ID] = *a
	return nil
}
func (f *fakeStore) UpdateAppSettings(_ context.Context, a domain.App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apps[a.ID] = a
	return nil
}
func (f *fakeStore) UpdateAppRepo(_ context.Context, id, fullName, branch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.RepoFullName, a.DefaultBranch = fullName, branch
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppStatus(_ context.Context, id string, st domain.AppStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.Status = st
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppHasDatabase(_ context.Context, id string, has bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.HasDatabase = has
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppHasCache(_ context.Context, id string, has bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.HasCache = has
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppStorage(_ context.Context, id string, has bool, days int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.HasStorage, a.StorageRetentionDays = has, days
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppNotify(_ context.Context, id string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.Notify = on
	f.apps[id] = a
	return nil
}
func (f *fakeStore) DeleteApp(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.apps, id)
	return nil
}
func (f *fakeStore) ListApps(_ context.Context, ownerID string) ([]domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.App
	for _, a := range f.apps {
		if ownerID == "" || a.OwnerID == ownerID {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeStore) ListAppsByStatus(_ context.Context, st domain.AppStatus) ([]domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.App
	for _, a := range f.apps {
		if a.Status == st {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeStore) CreateDeployment(_ context.Context, d *domain.Deployment) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, x := range f.deps {
		if x.AppID == d.AppID && x.Number > n {
			n = x.Number
		}
	}
	d.Number = n + 1
	if d.ID == "" {
		d.ID = "dep-" + d.AppID + "-" + string(rune('0'+d.Number))
	}
	d.StartedAt = time.Now()
	f.deps[d.ID] = *d
	return nil
}
func (f *fakeStore) HasInProgress(_ context.Context, appID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range f.deps {
		if d.AppID == appID && d.FinishedAt == nil {
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeStore) LiveDeployment(_ context.Context, appID string) (domain.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range f.deps {
		if d.AppID == appID && d.RolloutStatus == domain.PhaseSucceeded && !d.Superseded {
			return d, nil
		}
	}
	return domain.Deployment{}, store.ErrNotFound
}
func (f *fakeStore) ListInProgress(_ context.Context) ([]domain.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Deployment
	for _, d := range f.deps {
		if d.FinishedAt == nil {
			out = append(out, d)
		}
	}
	return out, nil
}
func (f *fakeStore) ListDeployments(_ context.Context, appID string, limit int) ([]domain.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Deployment
	for _, d := range f.deps {
		if d.AppID == appID {
			out = append(out, d)
		}
	}
	return out, nil
}
func (f *fakeStore) UpdateDeployment(_ context.Context, d domain.Deployment) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deps[d.ID] = d
	return nil
}
func (f *fakeStore) SupersedeOthers(_ context.Context, appID, liveID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, d := range f.deps {
		if d.AppID == appID && id != liveID && d.RolloutStatus == domain.PhaseSucceeded {
			d.Superseded = true
			f.deps[id] = d
		}
	}
	return nil
}
func (f *fakeStore) ListEnvVars(_ context.Context, appID string) ([]domain.EnvVar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.env[appID], nil
}
func (f *fakeStore) UpsertEnvVar(_ context.Context, appID, key, by string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, v := range f.env[appID] {
		if v.Key == key {
			f.env[appID][i].UpdatedBy = by
			return nil
		}
	}
	f.env[appID] = append(f.env[appID], domain.EnvVar{AppID: appID, Key: key, UpdatedBy: by})
	return nil
}
func (f *fakeStore) DeleteEnvVar(_ context.Context, appID, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	vars := f.env[appID]
	for i, v := range vars {
		if v.Key == key {
			f.env[appID] = append(vars[:i], vars[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}
func (f *fakeStore) Audit(_ context.Context, ev domain.AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audit = append(f.audit, ev)
	return nil
}
func (f *fakeStore) SetAppIcon(context.Context, string, []byte, string) error { return nil }

func (f *fakeStore) SetAppConfigManaged(_ context.Context, id string, keys []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.ConfigManaged = keys
	f.apps[id] = a
	return nil
}

func (f *fakeStore) ListCronJobs(_ context.Context, appID string) ([]domain.CronJob, error) {
	var out []domain.CronJob
	for _, j := range f.jobs {
		if appID == "" || j.AppID == appID {
			out = append(out, j)
		}
	}
	return out, nil
}

func (f *fakeStore) ListAllowlist(context.Context) ([]domain.AllowRule, error) {
	return f.allow, nil
}

type fakeGitHub struct {
	tokens int
	fsys   fs.FS // the repo snapshot, when a test wants runway.json read
}

func (g *fakeGitHub) Configured() bool                               { return true }
func (g *fakeGitHub) OrgInstallation(context.Context) (int64, error) { return 42, nil }
func (g *fakeGitHub) ListRepos(context.Context, int64) ([]ghapp.Repo, error) {
	return []ghapp.Repo{{ID: 7, FullName: "fufild/demo", Name: "demo", DefaultBranch: "main"}}, nil
}
func (g *fakeGitHub) GetRepo(_ context.Context, _, id int64) (ghapp.Repo, error) {
	return ghapp.Repo{ID: id, FullName: "fufild/demo", Name: "demo", DefaultBranch: "main"}, nil
}
func (g *fakeGitHub) BranchHead(context.Context, int64, string, string) (ghapp.Head, error) {
	return ghapp.Head{SHA: "abc123", Message: "hello"}, nil
}
func (g *fakeGitHub) SnapshotFS(context.Context, int64, string, string, string) (fs.FS, error) {
	if g.fsys != nil {
		return g.fsys, nil
	}
	return nil, errors.New("not used")
}
func (g *fakeGitHub) ReadFile(_ context.Context, _ int64, _, _, path string) ([]byte, error) {
	if g.fsys != nil {
		return fs.ReadFile(g.fsys, path)
	}
	return nil, errors.New("not found")
}

func (g *fakeGitHub) FreshInstallationToken(context.Context, int64) (string, error) {
	g.tokens++
	return "ghs_token", nil
}

type fakeSSM struct {
	mu     sync.Mutex
	params map[string]string
}

func (s *fakeSSM) PutSecure(_ context.Context, name, value string, _ map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.params[name] = value
	return nil
}
func (s *fakeSSM) GetSecure(_ context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.params[name]
	if !ok {
		return "", awsx.ErrNotFound
	}
	return v, nil
}

func (s *fakeSSM) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.params, name)
	return nil
}
func (s *fakeSSM) DeleteByPrefix(_ context.Context, prefix string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.params {
		if strings.HasPrefix(k, prefix) {
			delete(s.params, k)
		}
	}
	return nil
}
func (s *fakeSSM) ListNames(_ context.Context, prefix string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.params {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out, nil
}

type fakeBuild struct {
	started []map[string]string
	result  awsx.BuildResult
}

func (b *fakeBuild) Start(_ context.Context, _ string, env map[string]string, tokenParam string) (string, error) {
	env = copyMap(env)
	env["_token"] = tokenParam
	b.started = append(b.started, env)
	return "build-1", nil
}
func (b *fakeBuild) Get(context.Context, string) (awsx.BuildResult, error) { return b.result, nil }
func (b *fakeBuild) Stop(context.Context, string) error                    { return nil }

type fakeStacks struct {
	deployed  []string
	templates []string
	changed   bool
	status    awsx.StackStatus
	deleted   []string
}

func (s *fakeStacks) Deploy(_ context.Context, name, template, _ string, _ map[string]string) (bool, error) {
	s.deployed = append(s.deployed, name)
	s.templates = append(s.templates, template)
	return s.changed, nil
}
func (s *fakeStacks) Status(context.Context, string) (awsx.StackStatus, error) { return s.status, nil }
func (s *fakeStacks) Delete(_ context.Context, name string) error {
	s.deleted = append(s.deleted, name)
	return nil
}

type fakeImages struct {
	repos   []string
	deleted []string
	digest  string
}

func (i *fakeImages) EnsureRepo(_ context.Context, name string, _ map[string]string) (string, error) {
	i.repos = append(i.repos, name)
	return "123.dkr.ecr.us-east-1.amazonaws.com/" + name, nil
}
func (i *fakeImages) DeleteRepo(_ context.Context, name string) error {
	i.deleted = append(i.deleted, name)
	return nil
}
func (i *fakeImages) Digest(_ context.Context, name, tag string) (string, error) {
	if i.digest == "" {
		return "", awsx.ErrNotFound
	}
	return "123.dkr.ecr.us-east-1.amazonaws.com/" + name + "@" + i.digest, nil
}

type fakeLogs struct{}

func (fakeLogs) Filter(context.Context, string, string, time.Time, int) ([]awsx.LogLine, error) {
	return nil, nil
}
func (fakeLogs) Latest(context.Context, string, string, int) ([]awsx.LogLine, error) {
	return nil, nil
}
func (fakeLogs) Stream(context.Context, string, string, int) ([]awsx.LogLine, error) {
	return nil, nil
}

type fakeSecrets struct{}

func (fakeSecrets) GetJSON(context.Context, string) (map[string]string, error) { return nil, nil }

type fakeDB struct{ created, dropped []string }

func (d *fakeDB) Create(_ context.Context, app string) (string, error) {
	d.created = append(d.created, app)
	return "postgresql://app_" + app + ":pw@db:5432/app_" + app, nil
}
func (d *fakeDB) Drop(_ context.Context, app string) error {
	d.dropped = append(d.dropped, app)
	return nil
}

func copyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// --- harness -----------------------------------------------------------------

type harness struct {
	svc    *Service
	store  *fakeStore
	gh     *fakeGitHub
	ssm    *fakeSSM
	build  *fakeBuild
	stacks *fakeStacks
	images *fakeImages
	db     *fakeDB
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		store:  newFakeStore(),
		gh:     &fakeGitHub{},
		ssm:    &fakeSSM{params: map[string]string{}},
		build:  &fakeBuild{result: awsx.BuildResult{Status: awsx.BuildInProgress}},
		stacks: &fakeStacks{changed: true, status: awsx.StackStatus{State: awsx.StackInProgress, Raw: "CREATE_IN_PROGRESS"}},
		images: &fakeImages{},
		db:     &fakeDB{},
	}
	cfg := config.Config{
		Stage: "sandbox", PlatformName: "runway", BaseDomain: "sandbox.fufild.com", AWSRegion: "us-east-1",
		AWSAccountID: "123456789012", ECRRegistry: "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		CodeBuildProject: "runway-sandbox-build", ECSCluster: "runway-sandbox", VpcID: "vpc-1",
		PrivateSubnetIDs: []string{"subnet-a"}, AlbListenerArn: "arn:listener", AlbSgID: "sg-alb", DbSgID: "sg-db",
		AppStackRoleArn: "arn:role", SSMAppsRoot: "/runway/sandbox/apps", SSMBuildTokens: "/runway/sandbox/build/tokens",
		GitHubOrg: "fufild",
	}
	clients := &awsx.Clients{SSM: h.ssm, Build: h.build, Stacks: h.stacks, Images: h.images, Logs: fakeLogs{}, Secrets: fakeSecrets{}}
	h.svc = New(cfg, h.store, h.gh, clients, h.db, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
	return h
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

var actor = domain.User{ID: "u1", Email: "ceo@fufild.com", Role: domain.RoleMember}

func (h *harness) createApp(t *testing.T, wantDB bool) domain.App {
	t.Helper()
	app, err := h.svc.CreateApp(context.Background(), actor, CreateAppInput{
		Name: "demo", RepoID: 7, Builder: domain.BuilderStatic, Framework: "vite",
		BuildCommand: "npm run build", OutputDir: "dist", WantDatabase: wantDB,
	})
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	return app
}

func (h *harness) only(t *testing.T) domain.Deployment {
	t.Helper()
	deps, _ := h.store.ListInProgress(context.Background())
	if len(deps) != 1 {
		all := []domain.Deployment{}
		for _, d := range h.store.deps {
			all = append(all, d)
		}
		t.Fatalf("expected exactly one in-progress deployment, got %d (all: %+v)", len(deps), all)
	}
	return deps[0]
}

func (h *harness) latest(t *testing.T, appID string) domain.Deployment {
	t.Helper()
	var best domain.Deployment
	for _, d := range h.store.deps {
		if d.AppID == appID && d.Number > best.Number {
			best = d
		}
	}
	return best
}

// --- tests -------------------------------------------------------------------

func TestCreateAppProvisionsAndQueuesFirstDeploy(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, true)

	if len(h.images.repos) != 1 || h.images.repos[0] != "runway/demo" {
		t.Fatalf("ecr repo: %v", h.images.repos)
	}
	if len(h.db.created) != 1 || h.db.created[0] != "demo" {
		t.Fatalf("database: %v", h.db.created)
	}
	if v := h.ssm.params["/runway/sandbox/apps/demo/DATABASE_URL"]; !strings.HasPrefix(v, "postgresql://app_demo:") {
		t.Fatalf("DATABASE_URL not stored: %q", v)
	}
	if !app.HasDatabase {
		t.Fatal("app should have database")
	}
	d := h.only(t)
	if d.CommitSHA != "abc123" || d.BuildStatus != domain.PhasePending || d.Status() != domain.StatusQueued {
		t.Fatalf("first deployment: %+v", d)
	}
}

func TestHappyPathBuildThenRollout(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()

	// 1. pending -> build started with the plan's env and a staged token.
	h.svc.tick(ctx)
	d := h.only(t)
	if d.BuildStatus != domain.PhaseRunning || d.BuildID != "build-1" || d.Status() != domain.StatusBuilding {
		t.Fatalf("after start: %+v", d)
	}
	env := h.build.started[0]
	if env["BUILDER"] != "static" || env["BP_WEB_SERVER_ROOT"] != "dist" || env["BP_NODE_RUN_SCRIPTS"] != "build" || env["COMMIT_SHA"] != "abc123" {
		t.Fatalf("build env: %v", env)
	}
	if env["IMAGE_REPO"] != "123456789012.dkr.ecr.us-east-1.amazonaws.com/runway/demo" {
		t.Fatalf("image repo: %s", env["IMAGE_REPO"])
	}
	if h.ssm.params[env["_token"]] != "ghs_token" {
		t.Fatalf("token not staged at %s", env["_token"])
	}

	// 2. still building -> no change.
	h.svc.tick(ctx)
	if h.only(t).BuildStatus != domain.PhaseRunning {
		t.Fatal("should still be building")
	}

	// 3. build done -> digest resolved, token removed, rollout pending.
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:feed"
	h.svc.tick(ctx)
	d = h.only(t)
	if d.BuildStatus != domain.PhaseSucceeded || !strings.HasSuffix(d.ImageURI, "runway/demo@sha256:feed") || d.ScanPassed == nil || !*d.ScanPassed {
		t.Fatalf("after build: %+v", d)
	}
	if _, ok := h.ssm.params[env["_token"]]; ok {
		t.Fatal("build token should be deleted after the build")
	}
	if d.RolloutStatus != domain.PhasePending {
		t.Fatalf("rollout should be pending: %+v", d)
	}

	// 4. rollout pending -> stack deployed, running.
	h.svc.tick(ctx)
	d = h.only(t)
	if d.RolloutStatus != domain.PhaseRunning || d.Status() != domain.StatusDeploying {
		t.Fatalf("after deploy: %+v", d)
	}
	if len(h.stacks.deployed) != 1 || h.stacks.deployed[0] != "runway-app-demo" {
		t.Fatalf("stack: %v", h.stacks.deployed)
	}
	if !strings.Contains(h.stacks.templates[0], "sha256:feed") || !strings.Contains(h.stacks.templates[0], "demo.sandbox.fufild.com") {
		t.Fatal("template missing image or hostname")
	}

	// 5. in progress -> event text updated, still running.
	h.svc.tick(ctx)
	if d = h.only(t); d.StackEvent != "Creating service" {
		t.Fatalf("event: %q", d.StackEvent)
	}

	// 6. complete -> live, app active.
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusLive || d.FinishedAt == nil {
		t.Fatalf("should be live: %+v", d)
	}
	if a, _ := h.store.GetAppByID(ctx, app.ID); a.Status != domain.AppStatusActive {
		t.Fatalf("app status: %s", a.Status)
	}
}

func TestScanFailureMarksDeploymentFailed(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildFailed, FailedPhase: "POST_BUILD"}
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || d.ScanPassed == nil || *d.ScanPassed {
		t.Fatalf("expected failed with scan false: %+v", d)
	}
	if !strings.Contains(d.StackEvent, "Security scan") {
		t.Fatalf("reason should mention the scan: %q", d.StackEvent)
	}
	if d.RolloutStatus != domain.PhaseSkipped {
		t.Fatalf("rollout should be skipped: %s", d.RolloutStatus)
	}
	if busy, _ := h.store.HasInProgress(ctx, app.ID); busy {
		t.Fatal("failed deployment must not stay in progress")
	}
}

func TestRollbackSkipsBuildAndSupersedes(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()

	// Drive #1 to live quickly.
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)
	first := h.latest(t, app.ID)
	if first.Status() != domain.StatusLive {
		t.Fatalf("first should be live: %+v", first)
	}

	// Rollback to #1 (same image): build skipped, stack unchanged -> live at once.
	h.stacks.changed = false
	d, err := h.svc.Rollback(ctx, actor, app, first)
	if err != nil {
		t.Fatal(err)
	}
	if d.BuildStatus != domain.PhaseSkipped || d.Trigger != domain.TriggerRollback {
		t.Fatalf("rollback deployment: %+v", d)
	}
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusLive || d.Number != 2 {
		t.Fatalf("rollback should be live: %+v", d)
	}
	if prev := h.store.deps[first.ID]; prev.Status() != domain.StatusSuperseded {
		t.Fatalf("first should be superseded: %+v", prev)
	}
	if len(h.build.started) != 1 {
		t.Fatalf("rollback must not start a build, got %d builds", len(h.build.started))
	}
}

func TestBusyAppRejectsSecondTrigger(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	_, err := h.svc.Trigger(context.Background(), app, domain.TriggerManual, "x", "def", "again", "")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
}

func TestPushOnDefaultBranchDeploysOnlyKnownRepos(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	// finish the first deployment so the app is idle
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)

	var ev ghapp.PushEvent
	ev.Ref = "refs/heads/feature"
	ev.After = "fff"
	ev.Repository.ID = 7
	ev.Repository.FullName = "fufild/demo"
	ev.Repository.DefaultBranch = "main"
	h.svc.HandlePush(ev)
	if busy, _ := h.store.HasInProgress(ctx, app.ID); busy {
		t.Fatal("feature branch push must not deploy")
	}

	ev.Ref = "refs/heads/main"
	h.svc.HandlePush(ev)
	d := h.latest(t, app.ID)
	if d.Trigger != domain.TriggerPush || d.CommitSHA != "fff" || d.Number != 2 {
		t.Fatalf("push deployment: %+v", d)
	}

	ev.Repository.ID = 999 // unknown repo
	ev.After = "zzz"
	h.svc.HandlePush(ev)
	if h.latest(t, app.ID).CommitSHA != "fff" {
		t.Fatal("unknown repo must not deploy")
	}
}

func TestSetEnvWritesSSMAndRedeploys(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	// go live
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)

	if err := h.svc.SetEnv(ctx, actor, app, map[string]string{"API_KEY": "s3cret"}); err != nil {
		t.Fatal(err)
	}
	if h.ssm.params["/runway/sandbox/apps/demo/API_KEY"] != "s3cret" {
		t.Fatal("value not in SSM")
	}
	d := h.latest(t, app.ID)
	if d.Number != 2 || d.BuildStatus != domain.PhaseSkipped || d.ImageURI == "" {
		t.Fatalf("env change should redeploy the live image: %+v", d)
	}
	// The rollout template must now reference the secret.
	h.svc.tick(ctx)
	if tmpl := h.stacks.templates[len(h.stacks.templates)-1]; !strings.Contains(tmpl, "/runway/sandbox/apps/demo/API_KEY") {
		t.Fatal("template does not reference the new secret")
	}
	if err := h.svc.SetEnv(ctx, actor, app, map[string]string{"PORT": "1"}); err == nil {
		t.Fatal("PORT must be rejected")
	}
}

func TestDeleteAppTearsEverythingDown(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, true)
	ctx := context.Background()
	// finish deployment so no in-progress record blocks
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)

	if err := h.svc.DeleteApp(ctx, actor, app); err != nil {
		t.Fatal(err)
	}
	if len(h.stacks.deleted) != 1 {
		t.Fatalf("stack delete not requested: %v", h.stacks.deleted)
	}
	// Stack still going away -> nothing else yet.
	h.stacks.status = awsx.StackStatus{State: awsx.StackInProgress, Raw: "DELETE_IN_PROGRESS"}
	h.svc.tick(ctx)
	if _, err := h.store.GetAppByID(ctx, app.ID); err != nil {
		t.Fatal("app removed too early")
	}
	// Stack gone -> repo, params, database, row all removed.
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.svc.tick(ctx)
	if _, err := h.store.GetAppByID(ctx, app.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("app row should be gone")
	}
	if len(h.images.deleted) != 1 || len(h.db.dropped) != 1 {
		t.Fatalf("cleanup incomplete: images=%v db=%v", h.images.deleted, h.db.dropped)
	}
	if names, _ := h.ssm.ListNames(ctx, "/runway/sandbox/apps/demo"); len(names) != 0 {
		t.Fatalf("params left behind: %v", names)
	}
}

func TestAllowlistGatesCreate(t *testing.T) {
	h := newHarness(t)
	h.store.allow = []domain.AllowRule{{Pattern: "sandbox-*"}}
	_, err := h.svc.CreateApp(context.Background(), actor, CreateAppInput{Name: "demo", RepoID: 7, Builder: domain.BuilderStatic})
	if !errors.Is(err, ErrRepoNotAllowed) {
		t.Fatalf("want ErrRepoNotAllowed, got %v", err)
	}
	repos, err := h.svc.Repos(context.Background())
	if err != nil || len(repos) != 1 || repos[0].Allowed {
		t.Fatalf("repo should be listed but not allowed: %+v %v", repos, err)
	}
}

// A job app deploys headless: the stack the worker sends has no target group
// or listener rule, a service at zero, and the schedule for its "run" job.
func TestJobAppDeploysHeadless(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	// The fake store has no cron tables; mark the app as a job by hand.
	app.Kind, app.Replicas, app.StartCommand = domain.AppKindJob, 0, "python sync.py"
	if err := h.store.UpdateAppSettings(ctx, app); err != nil {
		t.Fatal(err)
	}
	h.store.jobs = []domain.CronJob{{AppID: app.ID, Name: domain.JobAppRunName, ScheduleExpr: "cron(0 2 * * ? *)", Enabled: true}}

	h.svc.tick(ctx) // build started
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:feed"
	h.svc.tick(ctx) // build done
	h.svc.tick(ctx) // stack deployed
	if len(h.stacks.templates) != 1 {
		t.Fatalf("stacks deployed: %d", len(h.stacks.templates))
	}
	tmpl := h.stacks.templates[0]
	for _, absent := range []string{`"TargetGroup"`, `"ListenerRule"`, `"LoadBalancers"`} {
		if strings.Contains(tmpl, absent) {
			t.Fatalf("job app template must not contain %s", absent)
		}
	}
	for _, want := range []string{`"DesiredCount": 0`, `"AWS::Scheduler::Schedule"`, `"Group": "job:run"`, `python sync.py`, `"Name": "runway-app-demo-run"`} {
		if !strings.Contains(tmpl, want) {
			t.Fatalf("job app template missing %s", want)
		}
	}
	// A web app with the same job gets a command override and keeps its address.
	app.Kind, app.Replicas = domain.AppKindWeb, 1
	_ = h.store.UpdateAppSettings(ctx, app)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	h.svc.tick(ctx) // live
	h.store.jobs[0].Name, h.store.jobs[0].Command = "nightly", "npm run report"
	if _, err := h.svc.Trigger(ctx, app, domain.TriggerManual, "alex", "abc123", "again", h.latest(t, app.ID).ImageURI); err != nil {
		t.Fatal(err)
	}
	h.svc.tick(ctx)
	tmpl = h.stacks.templates[len(h.stacks.templates)-1]
	for _, want := range []string{`"TargetGroup"`, `"ListenerRule"`, `"Group": "job:nightly"`, `\"command\":[\"sh\",\"-c\",\"npm run report\"]`} {
		if !strings.Contains(tmpl, want) {
			t.Fatalf("web app template missing %s", want)
		}
	}
}

// runway.json at the deployed commit is applied before the build starts: the
// keys it names are changed and recorded as owned by the file; the rest of
// the app is left alone, and the build uses the new settings.
func TestRepoConfigAppliedOnBuild(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.gh.fsys = fstest.MapFS{"runway.json": {Data: []byte(`{
		"build": {"buildCommand": "npm run build:prod"},
		"deploy": {"cpu": 512, "memoryMb": 1024, "requireSignIn": true, "colour": "blue"},
		"addons": {"redis": true}
	}`)}}

	h.svc.tick(ctx) // build start applies the file first
	got, _ := h.store.GetAppByID(ctx, app.ID)
	if got.CPU != 512 || got.BuildCommand != "npm run build:prod" || !got.HasCache {
		t.Fatalf("settings not applied: cpu=%d build=%q redis=%v", got.CPU, got.BuildCommand, got.HasCache)
	}
	if got.RequireAuth {
		t.Fatal("sign-in must not turn on while gating is unavailable")
	}
	if got.MemoryMB != 1024 || got.Replicas != app.Replicas || got.HealthPath != app.HealthPath {
		t.Fatal("keys the file does not mention must not change")
	}
	want := map[string]bool{"buildCommand": true, "cpu": true, "memoryMb": true, "redis": true}
	for _, k := range got.ConfigManaged {
		delete(want, k)
	}
	if len(want) != 0 || len(got.ConfigManaged) != 4 {
		t.Fatalf("managed keys: %v", got.ConfigManaged)
	}
	if env := h.build.started[0]; env["BP_NODE_RUN_SCRIPTS"] != "build:prod" {
		t.Fatalf("build must use the applied command: %v", env)
	}
	var applied *domain.AuditEvent
	for i := range h.store.audit {
		if h.store.audit[i].Action == "config.apply" {
			applied = &h.store.audit[i]
		}
	}
	if applied == nil || !strings.Contains(applied.Detail["warnings"].(string), `unknown key "colour"`) || !strings.Contains(applied.Detail["warnings"].(string), "requireSignIn") {
		t.Fatalf("audit: %+v", applied)
	}

	// The file removed: the keys stop being owned, the values stay.
	h.gh.fsys = fstest.MapFS{}
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:feed"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	h.svc.tick(ctx)
	if _, err := h.svc.Trigger(ctx, got, domain.TriggerManual, "alex", "def456", "again", ""); err != nil {
		t.Fatal(err)
	}
	h.svc.tick(ctx)
	got, _ = h.store.GetAppByID(ctx, app.ID)
	if len(got.ConfigManaged) != 0 || got.CPU != 512 {
		t.Fatalf("after file removed: managed=%v cpu=%d", got.ConfigManaged, got.CPU)
	}
}

// An impossible size in the file costs the size, not the whole file.
func TestRepoConfigBadSizeKeepsTheRest(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.gh.fsys = fstest.MapFS{"runway.json": {Data: []byte(`{"deploy": {"cpu": 1024}, "addons": {"redis": true}}`)}}
	h.svc.tick(ctx)
	got, _ := h.store.GetAppByID(ctx, app.ID)
	if got.CPU != app.CPU || !got.HasCache || len(got.ConfigManaged) != 1 || got.ConfigManaged[0] != "redis" {
		t.Fatalf("cpu=%d redis=%v managed=%v", got.CPU, got.HasCache, got.ConfigManaged)
	}
}
