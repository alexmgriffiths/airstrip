package deploy

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"

	"airstrip/api/internal/features"
	"testing/fstest"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/provision"
	"airstrip/api/internal/store"
)

// --- fakes -------------------------------------------------------------------

type fakeStore struct {
	mu       sync.Mutex
	apps     map[string]domain.App
	deps     map[string]domain.Deployment
	env      map[string][]domain.EnvVar
	audit    []domain.AuditEvent
	jobs     []domain.CronJob
	installs []domain.GitHubInstallation // GitHub App installations, attached or not
	// workspaces carries the scan policy each build runs under.
	workspaces map[string]domain.Workspace
}

func (f *fakeStore) GetWorkspace(_ context.Context, id string) (domain.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ws, ok := f.workspaces[id]
	if !ok {
		return domain.Workspace{}, store.ErrNotFound
	}
	return ws, nil
}

// setScanPolicy is how a test says what the workspace does with each class.
func (f *fakeStore) setScanPolicy(vulnerabilities, secrets domain.ScanPolicy) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ws := f.workspaces[workspace]
	ws.ScanVulnerabilities, ws.ScanSecrets = vulnerabilities, secrets
	f.workspaces[workspace] = ws
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		apps: map[string]domain.App{}, deps: map[string]domain.Deployment{}, env: map[string][]domain.EnvVar{},
		installs:   []domain.GitHubInstallation{{ID: 42, WorkspaceID: workspace, AccountLogin: "acme", AccountType: "Organization"}},
		workspaces: map[string]domain.Workspace{workspace: {ID: workspace, Slug: "acme", Name: "Acme"}},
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
func (f *fakeStore) ListAppsByRepoID(_ context.Context, repoID int64) ([]domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.App
	for _, a := range f.apps {
		if a.RepoID == repoID {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeStore) CreateApp(_ context.Context, a *domain.App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a.ID == "" {
		a.ID = "app-" + a.Name
	}
	if a.Slug == "" {
		a.Slug = domain.NewAppSlug(a.Name)
	}
	// Names are unique per workspace; the (workspace, repo) constraint is
	// left to the store integration test so tests here can reuse one repo.
	for _, other := range f.apps {
		if other.WorkspaceID == a.WorkspaceID && other.Name == a.Name {
			return store.ErrConflict
		}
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
func (f *fakeStore) ListApps(_ context.Context, workspaceID string) ([]domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.App
	for _, a := range f.apps {
		if workspaceID == "" || a.WorkspaceID == workspaceID {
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
	sort.Slice(out, func(i, j int) bool { return out[i].Number > out[j].Number })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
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
			f.env[appID][i].UpdatedAt = time.Now()
			return nil
		}
	}
	f.env[appID] = append(f.env[appID], domain.EnvVar{AppID: appID, Key: key, UpdatedBy: by, UpdatedAt: time.Now()})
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
	if ev.At.IsZero() {
		ev.At = time.Now() // the database stamps it
	}
	f.audit = append(f.audit, ev)
	return nil
}
func (f *fakeStore) SetAppIcon(context.Context, string, []byte, string) error { return nil }
func (f *fakeStore) GetDeploymentByID(_ context.Context, id string) (domain.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.deps[id]
	if !ok {
		return domain.Deployment{}, store.ErrNotFound
	}
	return d, nil
}
func (f *fakeStore) SetPendingPush(_ context.Context, id, sha, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.PendingSHA, a.PendingMessage = sha, msg
	f.apps[id] = a
	return nil
}

func (f *fakeStore) SetAppDetectedRuntime(_ context.Context, id string, detected domain.Runtime, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.DetectedRuntime, a.RuntimeReason = detected, reason
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetRuntimeNotice(_ context.Context, id, notice string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.RuntimeNotice = notice
	if notice == "" {
		a.RuntimeNoticeAt = nil
	} else {
		now := time.Now()
		a.RuntimeNoticeAt = &now
	}
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppShapeHash(_ context.Context, id, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.ShapeHash = hash
	f.apps[id] = a
	return nil
}
func (f *fakeStore) SetAppTenant(_ context.Context, id, tenant string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[id]
	a.TenantID = tenant
	f.apps[id] = a
	return nil
}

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

type fakeGitHub struct {
	tokens int
	fsys   fs.FS // the repo snapshot, when a test wants airstrip.json read
}

func (g *fakeGitHub) Configured() bool { return true }
func (g *fakeGitHub) GetInstallation(_ context.Context, id int64) (ghapp.Installation, error) {
	var in ghapp.Installation
	in.ID, in.Account.Login, in.Account.Type, in.Account.ID = id, "acme", "Organization", 1
	return in, nil
}
func (g *fakeGitHub) ListReposFor(context.Context, int64) ([]ghapp.Repo, error) {
	return []ghapp.Repo{{ID: 7, FullName: "acme/demo", Name: "demo", DefaultBranch: "main"}}, nil
}
func (g *fakeGitHub) GetRepo(_ context.Context, _, id int64) (ghapp.Repo, error) {
	return ghapp.Repo{ID: id, FullName: "acme/demo", Name: "demo", DefaultBranch: "main"}, nil
}
func (g *fakeGitHub) BranchHead(context.Context, int64, string, string) (ghapp.Head, error) {
	return ghapp.Head{SHA: "abc123", Message: "hello"}, nil
}
func (g *fakeGitHub) SnapshotFor(context.Context, int64, string, string, string) (fs.FS, error) {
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
	stopped []string
}

func (b *fakeBuild) Start(_ context.Context, _ string, env map[string]string, tokenParam string) (string, error) {
	env = copyMap(env)
	env["_token"] = tokenParam
	b.started = append(b.started, env)
	return "build-1", nil
}
func (b *fakeBuild) Get(context.Context, string) (awsx.BuildResult, error) { return b.result, nil }
func (b *fakeBuild) Stop(_ context.Context, id string) error {
	b.stopped = append(b.stopped, id)
	return nil
}

type fakeStacks struct {
	mu          sync.Mutex
	deployed    []string
	templates   []string
	changed     bool
	status      awsx.StackStatus
	deleted     []string
	lastFailure string
	resourceID  string
	cancelled   []string
	outputs     map[string]string
}

func (s *fakeStacks) LastFailure(context.Context, string) string { return s.lastFailure }
func (s *fakeStacks) Outputs(context.Context, string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copyMap(s.outputs), nil
}
func (s *fakeStacks) CancelUpdate(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelled = append(s.cancelled, name)
	return nil
}
func (s *fakeStacks) ResourceID(context.Context, string, string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resourceID, nil
}

type fakeTargets struct{ health awsx.TargetHealth }

func (f *fakeTargets) Health(context.Context, string) (awsx.TargetHealth, error) {
	return f.health, nil
}

// setStatus is for tests that race a background goroutine against the fake.
func (s *fakeStacks) setStatus(st awsx.StackStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = st
}

type fakeBuckets struct {
	exists, empty bool
	deleted       []string
}

func (b *fakeBuckets) EmptyAndDelete(_ context.Context, name string) error {
	b.deleted = append(b.deleted, name)
	b.exists = false
	return nil
}
func (b *fakeBuckets) Empty(context.Context, string) (bool, bool, error) {
	return b.exists, b.empty, nil
}

func (s *fakeStacks) Deploy(_ context.Context, name, template, _ string, _ map[string]string) (bool, error) {
	s.deployed = append(s.deployed, name)
	s.templates = append(s.templates, template)
	return s.changed, nil
}
func (s *fakeStacks) Status(context.Context, string) (awsx.StackStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, nil
}
func (s *fakeStacks) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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

type fakeLogs struct {
	// grep is what Grep answers with, for the scan read-back.
	grep []string
}

func (*fakeLogs) Filter(context.Context, string, string, time.Time, int) ([]awsx.LogLine, error) {
	return nil, nil
}
func (*fakeLogs) Latest(context.Context, string, string, int) ([]awsx.LogLine, error) {
	return nil, nil
}
func (*fakeLogs) Stream(context.Context, string, string, int) ([]awsx.LogLine, error) {
	return nil, nil
}
func (l *fakeLogs) Grep(_ context.Context, _, _, _ string, _ int) ([]awsx.LogLine, error) {
	var out []awsx.LogLine
	for _, m := range l.grep {
		out = append(out, awsx.LogLine{Time: time.Now(), Message: m})
	}
	return out, nil
}

type fakeSecrets struct{}

func (fakeSecrets) GetJSON(context.Context, string) (map[string]string, error) { return nil, nil }

type fakeDB struct{ created, dropped []string }

func (d *fakeDB) Create(_ context.Context, app string, _ domain.AppTier) (provision.Credentials, error) {
	d.created = append(d.created, app)
	return provision.Credentials{URL: "postgresql://app_" + app + ":pw@db:5432/app_" + app}, nil
}
func (d *fakeDB) EnsurePooler(context.Context, string) error { return nil }
func (d *fakeDB) EnsureTelemetryStore(_ context.Context, platform, password string) (string, error) {
	d.created = append(d.created, "telemetry")
	return "postgresql://" + platform + "_telemetry:" + password + "@db:5432/" + platform + "_telemetry?sslmode=require", nil
}
func (d *fakeDB) HasPoolerAuth(context.Context, string) (bool, error) { return true, nil }
func (d *fakeDB) Drop(_ context.Context, app string) error {
	d.dropped = append(d.dropped, app)
	return nil
}
func (d *fakeDB) EnsureLimits(context.Context, string, domain.AppTier) error { return nil }
func (d *fakeDB) SetConnectionLimit(context.Context, string, int) error      { return nil }
func (d *fakeDB) SetReadOnly(context.Context, string, bool) error            { return nil }
func (d *fakeDB) TerminateBackends(context.Context, string) error            { return nil }
func (d *fakeDB) Stats(context.Context) (provision.Stats, error)             { return provision.Stats{}, nil }

func copyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// --- harness -----------------------------------------------------------------

type harness struct {
	t       *testing.T
	svc     *Service
	store   *fakeStore
	gh      *fakeGitHub
	ssm     *fakeSSM
	build   *fakeBuild
	stacks  *fakeStacks
	images  *fakeImages
	logs    *fakeLogs
	db      *fakeDB
	clients *awsx.Clients
}

type fakeAuth struct{ uris []string }

func (a *fakeAuth) EnsureClient(_ context.Context, _, _, _ string, uris []string) error {
	a.uris = uris
	return nil
}
func (a *fakeAuth) SetRedirectURIs(_ context.Context, _ string, uris []string) error {
	a.uris = uris
	return nil
}

// enableGating makes sign-in available, as it is on the live platform.
func (h *harness) enableGating() {
	h.t.Cleanup(features.Set(features.AppSignInGating, true))
	h.clients.Auth = &fakeAuth{}
	h.svc.authReady.Store(true)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		t:      t,
		store:  newFakeStore(),
		gh:     &fakeGitHub{},
		ssm:    &fakeSSM{params: map[string]string{}},
		build:  &fakeBuild{result: awsx.BuildResult{Status: awsx.BuildInProgress}},
		stacks: &fakeStacks{changed: true, status: awsx.StackStatus{State: awsx.StackInProgress, Raw: "CREATE_IN_PROGRESS"}},
		images: &fakeImages{},
		logs:   &fakeLogs{},
		db:     &fakeDB{},
	}
	cfg := config.Config{
		Stage: "sandbox", PlatformName: "airstrip", ProductName: "Airstrip", BaseDomain: "airstrip.test", AWSRegion: "us-east-1",
		AWSAccountID: "123456789012", ECRRegistry: "123456789012.dkr.ecr.us-east-1.amazonaws.com",
		CodeBuildProject: "airstrip-sandbox-build", ECSCluster: "airstrip-sandbox", VpcID: "vpc-1",
		PrivateSubnetIDs: []string{"subnet-a"}, AlbListenerArn: "arn:listener", AlbSgID: "sg-alb", DbSgID: "sg-db",
		AppStackRoleArn: "arn:role", SSMAppsRoot: "/airstrip/sandbox/apps", SSMWorkspacesRoot: "/airstrip/sandbox/workspaces", SSMBuildTokens: "/airstrip/sandbox/build/tokens",
	}
	clients := &awsx.Clients{SSM: h.ssm, Build: h.build, Stacks: h.stacks, Images: h.images, Logs: h.logs, Secrets: fakeSecrets{}}
	h.clients = clients
	h.svc = New(cfg, h.store, h.gh, clients, h.db, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
	return h
}

// workspace is the one every test actor acts in.
const workspace = "ws1"

var adminActor = domain.User{ID: "u9", Email: "alex@example.com", WorkspaceID: workspace, Role: domain.RoleAdmin}

func (h *harness) auditActions() []string {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	var out []string
	for _, ev := range h.store.audit {
		out = append(out, ev.Action)
	}
	return out
}

func hasAction(actions []string, want string) bool {
	for _, a := range actions {
		if a == want {
			return true
		}
	}
	return false
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

var actor = domain.User{ID: "u1", Email: "ceo@example.com", WorkspaceID: workspace, Role: domain.RoleMember}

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

	if !strings.HasPrefix(app.Slug, "demo-") || len(app.Slug) != len("demo-")+4 || app.WorkspaceID != workspace {
		t.Fatalf("slug and workspace: %+v", app)
	}
	if len(h.images.repos) != 1 || h.images.repos[0] != "airstrip/"+app.Slug {
		t.Fatalf("ecr repo: %v", h.images.repos)
	}
	if len(h.db.created) != 1 || h.db.created[0] != app.Slug {
		t.Fatalf("database: %v", h.db.created)
	}
	if v := h.ssm.params["/airstrip/sandbox/apps/"+app.Slug+"/DATABASE_URL"]; !strings.HasPrefix(v, "postgresql://app_"+app.Slug+":") {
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
	if env["IMAGE_REPO"] != "123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/"+app.Slug || env["APP_SLUG"] != app.Slug {
		t.Fatalf("image repo: %s app: %s", env["IMAGE_REPO"], env["APP_SLUG"])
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
	if d.BuildStatus != domain.PhaseSucceeded || !strings.HasSuffix(d.ImageURI, "airstrip/"+app.Slug+"@sha256:feed") || d.ScanPassed == nil || !*d.ScanPassed {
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
	if len(h.stacks.deployed) != 1 || h.stacks.deployed[0] != "airstrip-app-"+app.Slug {
		t.Fatalf("stack: %v", h.stacks.deployed)
	}
	if !strings.Contains(h.stacks.templates[0], "sha256:feed") || !strings.Contains(h.stacks.templates[0], app.Slug+".airstrip.test") {
		t.Fatal("template missing image or hostname")
	}
	if strings.Contains(h.stacks.templates[0], "demo.airstrip.test") {
		t.Fatal("the display name must not be the hostname")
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
	h.build.result = awsx.BuildResult{Status: awsx.BuildFailed, FailedPhase: "POST_BUILD", LogGroup: "g", LogStream: "s"}
	// No verdict in the log yet: one more look before giving up.
	h.svc.tick(ctx)
	if d := h.latest(t, app.ID); d.FinishedAt != nil || d.StackEvent != readingScan {
		t.Fatalf("should wait one tick for the log: %+v", d)
	}
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || d.ScanPassed == nil || *d.ScanPassed {
		t.Fatalf("expected failed with scan false: %+v", d)
	}
	if !strings.Contains(strings.ToLower(d.StackEvent), "security scan") {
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
	ev.Repository.FullName = "acme/demo"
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
	if h.ssm.params["/airstrip/sandbox/apps/"+app.Slug+"/API_KEY"] != "s3cret" {
		t.Fatal("value not in SSM")
	}
	d := h.latest(t, app.ID)
	if d.Number != 2 || d.BuildStatus != domain.PhasePending {
		t.Fatalf("env change should rebuild with the new variables: %+v", d)
	}
	// The build receives the variables, then the rollout references the secret.
	h.images.digest = ""
	h.svc.tick(ctx)
	h.images.digest = "sha256:two"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	if tmpl := h.stacks.templates[len(h.stacks.templates)-1]; !strings.Contains(tmpl, h.latest(t, app.ID).RuntimeConfigPrefix+"/API_KEY") {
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
	if names, _ := h.ssm.ListNames(ctx, "/airstrip/sandbox/apps/"+app.Slug); len(names) != 0 {
		t.Fatalf("params left behind: %v", names)
	}
}

// Every repository the workspace's installations can see is deployable:
// the listing carries the installation it is reached through, and creating
// an app from one of them just works.
func TestReposListsWhatTheInstallationSees(t *testing.T) {
	h := newHarness(t)
	repos, err := h.svc.Repos(context.Background(), workspace)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/demo" || repos[0].InstallationID != 42 {
		t.Fatalf("repo listing: %+v %v", repos, err)
	}
	if _, err := h.svc.CreateApp(context.Background(), actor, CreateAppInput{Name: "demo", RepoID: 7, Builder: domain.BuilderStatic}); err != nil {
		t.Fatalf("a repo the installation sees is deployable: %v", err)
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
	for _, want := range []string{`"DesiredCount": 0`, `"AWS::Scheduler::Schedule"`, `"Group": "job:run"`, `python sync.py`, `"Name": "airstrip-app-` + app.Slug + `-run"`} {
		if !strings.Contains(tmpl, want) {
			t.Fatalf("job app template missing %s", want)
		}
	}
	// Finish the job release before changing its desired settings.
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	h.svc.tick(ctx)
	// A web app with the same job gets a command override and keeps its address.
	app.Kind, app.Replicas = domain.AppKindWeb, 1
	_ = h.store.UpdateAppSettings(ctx, app)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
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

// airstrip.json at the deployed commit is applied before the build starts: the
// keys it names are changed and recorded as owned by the file; the rest of
// the app is left alone, and the build uses the new settings.
func TestRepoConfigAppliedOnBuild(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.gh.fsys = fstest.MapFS{"airstrip.json": {Data: []byte(`{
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
	h.gh.fsys = fstest.MapFS{"airstrip.json": {Data: []byte(`{"deploy": {"cpu": 1024}, "addons": {"redis": true}}`)}}
	h.svc.tick(ctx)
	got, _ := h.store.GetAppByID(ctx, app.ID)
	if got.CPU != app.CPU || !got.HasCache || len(got.ConfigManaged) != 1 || got.ConfigManaged[0] != "redis" {
		t.Fatalf("cpu=%d redis=%v managed=%v", got.CPU, got.HasCache, got.ConfigManaged)
	}
}

const scanLogSample = `SCAN_FINDING {"kind":"vuln","id":"CVE-2023-44270","package":"postcss","path":"workspace/node_modules/postcss/package.json","type":"node-pkg","class":"lang-pkgs","installed":"8.4.31","fixed":"8.4.31","severity":"HIGH","title":"PostCSS","url":"https://avd.aquasec.com/nvd/cve-2023-44270","line":0}
SCAN_FINDING {"kind":"vuln","id":"CVE-2026-1111","package":"libssl3t64","path":"ubuntu 24.04","type":"ubuntu","class":"os-pkgs","installed":"1","fixed":"2","severity":"HIGH","title":"openssl","url":"","line":0}
SCAN_VERDICT {"total":2,"vulnerabilities":2,"secrets":0,"blocking":["vulnerabilities"]}`

// secretLogSample is a scan that found a secret and a vulnerability, under
// the product defaults: secrets stop the build, vulnerabilities do not.
const secretLogSample = `SCAN_FINDING {"kind":"secret","id":"aws-access-key-id","package":"","path":"workspace/.env","type":"secret","class":"secret","installed":"","fixed":"","severity":"CRITICAL","title":"AWS Access Key ID","url":"","line":3}
SCAN_FINDING {"kind":"vuln","id":"CVE-2023-44270","package":"postcss","path":"workspace/node_modules/postcss/package.json","type":"node-pkg","class":"lang-pkgs","installed":"8.4.31","fixed":"8.4.31","severity":"HIGH","title":"PostCSS","url":"","line":0}
SCAN_VERDICT {"total":2,"vulnerabilities":1,"secrets":1,"blocking":["secrets"]}`

// The defaults every workspace starts on reach the build, and a build that
// only found vulnerabilities under them goes live with the findings on it.
func TestWarnPolicyDeploysWithFindingsAttached(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	if got := h.build.started[0]["SCAN_VULNERABILITIES"]; got != "warn" {
		t.Fatalf("SCAN_VULNERABILITIES: %q", got)
	}
	if got := h.build.started[0]["SCAN_SECRETS"]; got != "block" {
		t.Fatalf("SCAN_SECRETS: %q", got)
	}
	// The gate reported the vulnerability and let the build through.
	h.logs.grep = []string{
		`SCAN_FINDING {"kind":"vuln","id":"CVE-2023-44270","package":"postcss","path":"workspace/node_modules/postcss/package.json","type":"node-pkg","class":"lang-pkgs","installed":"8.4.31","fixed":"8.4.31","severity":"HIGH","title":"PostCSS","url":"","line":0}`,
		`SCAN_VERDICT {"total":1,"vulnerabilities":1,"secrets":0,"blocking":[]}`,
	}
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded, LogGroup: "g", LogStream: "s"}
	h.images.digest = "sha256:ok"
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.BuildStatus != domain.PhaseSucceeded || d.ScanPassed == nil || !*d.ScanPassed {
		t.Fatalf("build should pass under a warn policy: %+v", d)
	}
	if d.ScanBlocked != "" {
		t.Fatalf("nothing should be recorded as blocking: %q", d.ScanBlocked)
	}
	if len(d.ScanFindings) != 1 || d.ScanFindings[0].ID != "CVE-2023-44270" {
		t.Fatalf("the warned finding should stay on the deployment: %+v", d.ScanFindings)
	}
	// The rollout carries on and the deployment goes live with them.
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusLive {
		t.Fatalf("warned findings must not stop the rollout: %+v", d)
	}
	if len(d.ScanFindings) != 1 {
		t.Fatalf("findings should survive the rollout: %+v", d.ScanFindings)
	}
}

// A workspace that chose to block on vulnerabilities gets the old behavior,
// and the reason names the class that stopped it.
func TestBlockPolicyFailsTheBuildAndNamesTheClass(t *testing.T) {
	h := newHarness(t)
	h.store.setScanPolicy(domain.PolicyBlock, domain.PolicyBlock)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	if got := h.build.started[0]["SCAN_VULNERABILITIES"]; got != "block" {
		t.Fatalf("SCAN_VULNERABILITIES: %q", got)
	}
	h.logs.grep = strings.Split(scanLogSample, "\n")
	h.build.result = awsx.BuildResult{Status: awsx.BuildFailed, FailedPhase: "POST_BUILD", LogGroup: "g", LogStream: "s"}
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || d.ScanPassed == nil || *d.ScanPassed {
		t.Fatalf("expected failed with scan false: %+v", d)
	}
	if d.ScanBlocked != domain.ScanVulnerabilities {
		t.Fatalf("blocking class: %q", d.ScanBlocked)
	}
	if !strings.Contains(d.StackEvent, "known vulnerability in the app's dependencies") {
		t.Fatalf("reason should name the class: %q", d.StackEvent)
	}
}

// Secrets stop the build on the defaults; the deployment names secrets even
// though a vulnerability was reported alongside it.
func TestSecretsBlockOnTheDefaults(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	h.logs.grep = strings.Split(secretLogSample, "\n")
	h.build.result = awsx.BuildResult{Status: awsx.BuildFailed, FailedPhase: "POST_BUILD", LogGroup: "g", LogStream: "s"}
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.ScanBlocked != domain.ScanSecrets {
		t.Fatalf("blocking class: %q", d.ScanBlocked)
	}
	if !strings.Contains(d.StackEvent, "1 secret in the app's files.") {
		t.Fatalf("reason should name the secret only: %q", d.StackEvent)
	}
	if !strings.Contains(d.StackEvent, "1 finding is reported below without stopping the deployment") {
		t.Fatalf("reason should say the vulnerability only warned: %q", d.StackEvent)
	}
}

// The override is the "deploy anyway" the product needs: a workspace admin
// rebuilds the same commit with the class that stopped it demoted for that
// build alone. Secrets included, and nothing is written to any allow list.
func TestScanOverrideRebuildsWithTheClassDemoted(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	h.logs.grep = strings.Split(secretLogSample, "\n")
	h.build.result = awsx.BuildResult{Status: awsx.BuildFailed, FailedPhase: "POST_BUILD", LogGroup: "g", LogStream: "s"}
	h.svc.tick(ctx)
	blocked := h.latest(t, app.ID)
	if blocked.ScanBlocked != domain.ScanSecrets {
		t.Fatalf("setup: %+v", blocked)
	}

	// A member may not take this decision.
	if _, err := h.svc.OverrideScan(ctx, actor, app, blocked); !errors.Is(err, ErrOverrideNeedsAdmin) {
		t.Fatalf("member override: %v", err)
	}
	// Nothing to override on a deployment the scan did not stop.
	if _, err := h.svc.OverrideScan(ctx, adminActor, app, domain.Deployment{Number: 99}); !errors.Is(err, ErrScanNotBlocked) {
		t.Fatalf("nothing blocked: %v", err)
	}

	d, err := h.svc.OverrideScan(ctx, adminActor, app, blocked)
	if err != nil {
		t.Fatalf("override: %v", err)
	}
	if d.CommitSHA != blocked.CommitSHA || d.Number <= blocked.Number {
		t.Fatalf("override should redeploy the same commit: %+v", d)
	}
	if len(d.ScanWarnOnly) != 1 || d.ScanWarnOnly[0] != domain.ScanSecrets {
		t.Fatalf("demoted classes: %v", d.ScanWarnOnly)
	}
	if !hasAction(h.auditActions(), "scan.override") {
		t.Fatalf("audit: %v", h.auditActions())
	}

	// The rebuild runs with secrets demoted for this build only; the
	// workspace still blocks on them for the next push.
	h.build.result = awsx.BuildResult{Status: awsx.BuildInProgress}
	h.svc.tick(ctx)
	env := h.build.started[len(h.build.started)-1]
	if env["SCAN_SECRETS"] != "warn" || env["COMMIT_SHA"] != blocked.CommitSHA {
		t.Fatalf("override build env: %+v", env)
	}
	ws, _ := h.store.GetWorkspace(ctx, workspace)
	if ws.ScanPolicyFor(domain.ScanSecrets) != domain.PolicyBlock {
		t.Fatalf("the workspace setting must not change: %+v", ws)
	}
}

func TestScanFindingsReadBackAndExplained(t *testing.T) {
	h := newHarness(t)
	h.store.setScanPolicy(domain.PolicyBlock, domain.PolicyBlock)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	h.logs.grep = strings.Split(scanLogSample, "\n")
	h.build.result = awsx.BuildResult{Status: awsx.BuildFailed, FailedPhase: "POST_BUILD", LogGroup: "g", LogStream: "s"}
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || d.ScanPassed == nil || *d.ScanPassed {
		t.Fatalf("expected failed with scan false: %+v", d)
	}
	if len(d.ScanFindings) != 2 {
		t.Fatalf("findings: %+v", d.ScanFindings)
	}
	if !strings.Contains(d.StackEvent, "blocked this build: 1 known vulnerability in the app's dependencies with a fix available and 1 known vulnerability in the base image's system packages") {
		t.Fatalf("reason: %q", d.StackEvent)
	}
}

// No allow list reaches the build: the gate is told the workspace's policy
// and nothing else, and a passing scan keeps its warned findings on record.
func TestBuildCarriesNoAllowListAndKeepsWarnedFindings(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx)
	if _, ok := h.build.started[0]["TRIVY_ALLOW"]; ok {
		t.Fatalf("the build env must carry no allow list: %+v", h.build.started[0])
	}
	h.logs.grep = []string{
		`SCAN_FINDING {"kind":"vuln","id":"CVE-2026-1111","package":"libssl3t64","path":"ubuntu","type":"ubuntu","class":"os-pkgs","installed":"1","fixed":"2","severity":"HIGH","title":"openssl","url":"","line":0}`,
		`SCAN_VERDICT {"total":1,"vulnerabilities":1,"secrets":0,"blocking":[]}`,
	}
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded, LogGroup: "g", LogStream: "s"}
	h.images.digest = "sha256:ok"
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.BuildStatus != domain.PhaseSucceeded || d.ScanPassed == nil || !*d.ScanPassed {
		t.Fatalf("build should pass: %+v", d)
	}
	if len(d.ScanFindings) != 1 || d.ScanFindings[0].ID != "CVE-2026-1111" {
		t.Fatalf("warned finding should be kept: %+v", d.ScanFindings)
	}
}

// With the app-sign-in-gating flag off (the default) requireAuth is forced
// off silently: no admin check, no error, nothing audited, and the template
// carries no authenticate-oidc action even for an app that was gated.
func TestSignInFlagOffForcesPublic(t *testing.T) {
	h := newHarness(t)
	h.clients.Auth = &fakeAuth{}
	h.svc.authReady.Store(true) // Dex is wired in, but the flag decides
	ctx := context.Background()
	if h.svc.AuthGatingAvailable() {
		t.Fatal("gating must be unavailable while the flag is off")
	}
	on := true
	app, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "open", RepoID: 7, Builder: domain.BuilderStatic, OutputDir: "dist", RequireAuth: &on})
	if err != nil {
		t.Fatal(err)
	}
	if app.RequireAuth {
		t.Fatal("requireAuth must be forced off while the flag is off")
	}
	if _, err := h.svc.UpdateApp(ctx, actor, app, UpdateAppInput{RequireAuth: &on}); err != nil {
		t.Fatalf("a member setting requireAuth with the flag off must not error: %v", err)
	}
	app.RequireAuth = true // an app gated before the flag went off
	if h.svc.spec(app, "img", nil, nil).RequireAuth {
		t.Fatal("the template must not gate while the flag is off")
	}
}

func TestSignInDefaultsOnAndPublicIsAdminOnly(t *testing.T) {
	h := newHarness(t)
	h.enableGating()
	ctx := context.Background()
	app, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "gated", RepoID: 7, Builder: domain.BuilderStatic, OutputDir: "dist"})
	if err != nil {
		t.Fatal(err)
	}
	if !app.RequireAuth {
		t.Fatal("a web app must require sign-in by default")
	}
	off := false
	if _, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "open", RepoID: 7, Builder: domain.BuilderStatic, OutputDir: "dist", RequireAuth: &off}); !errors.Is(err, ErrPublicNeedsAdmin) {
		t.Fatalf("member asking for a public app: %v", err)
	}
	pub, err := h.svc.CreateApp(ctx, adminActor, CreateAppInput{Name: "open", RepoID: 7, Builder: domain.BuilderStatic, OutputDir: "dist", RequireAuth: &off})
	if err != nil || pub.RequireAuth {
		t.Fatalf("admin public app: %v %+v", err, pub)
	}
	if !hasAction(h.auditActions(), "app.public") {
		t.Fatal("making an app public must be audited")
	}
	// Settings: a member can turn sign-in on, never off.
	if _, err := h.svc.UpdateApp(ctx, actor, app, UpdateAppInput{RequireAuth: &off}); !errors.Is(err, ErrPublicNeedsAdmin) {
		t.Fatalf("member turning sign-in off: %v", err)
	}
	on := true
	if _, err := h.svc.UpdateApp(ctx, actor, pub, UpdateAppInput{RequireAuth: &on}); err != nil {
		t.Fatalf("member turning sign-in on: %v", err)
	}
	if got, err := h.svc.UpdateApp(ctx, adminActor, app, UpdateAppInput{RequireAuth: &off}); err != nil || got.RequireAuth {
		t.Fatalf("admin turning sign-in off: %v %+v", err, got)
	}
	// A job app never has sign-in, whatever the default (the fake store has
	// no cron tables, so the create stops after the app row is written).
	job, _ := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "nightly", RepoID: 7, Builder: domain.BuilderBuildpacks, Kind: domain.AppKindJob, Schedule: "every 15 minutes"})
	if job.RequireAuth {
		t.Fatalf("job app must not require sign-in: %+v", job)
	}
}

func TestSignInDefaultOffWithoutGating(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	if app.RequireAuth {
		t.Fatal("no gating, no sign-in")
	}
}

func TestRepoConfigCannotTurnSignInOff(t *testing.T) {
	h := newHarness(t)
	h.enableGating()
	ctx := context.Background()
	app, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "demo", RepoID: 7, Builder: domain.BuilderStatic, OutputDir: "dist"})
	if err != nil || !app.RequireAuth {
		t.Fatalf("create: %v %+v", err, app)
	}
	h.gh.fsys = fstest.MapFS{"airstrip.json": {Data: []byte(`{"deploy": {"requireSignIn": false}}`)}}
	h.svc.tick(ctx)
	got, _ := h.store.GetAppByID(ctx, app.ID)
	if !got.RequireAuth {
		t.Fatal("airstrip.json must not make an app public")
	}
	if len(got.ConfigManaged) != 0 {
		t.Fatalf("an ignored key is not owned: %v", got.ConfigManaged)
	}
	var warned bool
	for _, ev := range h.store.audit {
		if ev.Action == "config.apply" && strings.Contains(ev.Detail["warnings"].(string), "admin action") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("the ignored key must be explained in the audit row")
	}
}

// A commit that was already built and pushed is not built again: app image
// tags are immutable, so the push would fail. The rollout reuses the image.
func TestDeployReusesImageAlreadyBuiltForCommit(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.images.digest = "sha256:already"
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.BuildStatus != domain.PhaseSkipped || d.ImageURI == "" || d.ScanPassed == nil || !*d.ScanPassed {
		t.Fatalf("should reuse the image: %+v", d)
	}
	if len(h.build.started) != 0 {
		t.Fatal("no build may start when the image exists")
	}
	h.svc.tick(ctx)
	if d := h.latest(t, app.ID); d.RolloutStatus != domain.PhaseRunning || len(h.stacks.deployed) != 1 {
		t.Fatalf("rollout should start from the reused image: %+v", d)
	}
}

// A bucket left behind by a failed first creation is removed before the
// stack is created again; one with files in it is never touched.
func TestOrphanBucketClearedBeforeFirstStackCreation(t *testing.T) {
	h := newHarness(t)
	buckets := &fakeBuckets{exists: true, empty: true}
	h.clients.Buckets = buckets
	app := h.createApp(t, false)
	ctx := context.Background()
	_ = h.store.SetAppStorage(ctx, app.ID, true, 90)
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.images.digest = "sha256:img"
	h.svc.tick(ctx) // build skipped: image exists
	h.svc.tick(ctx) // rollout: clears the leftover, then deploys
	if len(buckets.deleted) != 1 || len(h.stacks.deployed) != 1 {
		t.Fatalf("leftover bucket should be removed then the stack created: deleted=%v deployed=%v", buckets.deleted, h.stacks.deployed)
	}
	if !hasAction(h.auditActions(), "storage.orphan_removed") {
		t.Fatal("removal must be audited")
	}

	// Files in it: refuse, in plain words.
	h2 := newHarness(t)
	h2.clients.Buckets = &fakeBuckets{exists: true, empty: false}
	app2 := h2.createApp(t, false)
	_ = h2.store.SetAppStorage(ctx, app2.ID, true, 0)
	h2.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h2.images.digest = "sha256:img"
	h2.svc.tick(ctx)
	h2.svc.tick(ctx)
	d := h2.latest(t, app2.ID)
	if d.Status() != domain.StatusFailed || !strings.Contains(d.StackEvent, "has files in it") || len(h2.stacks.deployed) != 0 {
		t.Fatalf("non-empty bucket must block with a reason: %+v", d)
	}
}

// A stack that vanished between two polls reports why it failed.
func TestMissingStackReportsLastFailure(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.images.digest = "sha256:img"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.stacks.lastFailure = "Bucket: Resource handler returned message: User: x is not authorized to perform: s3:PutBucketCORS"
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || !strings.Contains(d.StackEvent, "missing a permission") || !strings.Contains(d.StackEvent, "s3:PutBucketCORS") {
		t.Fatalf("reason: %+v", d)
	}
}

// A first creation that CloudFormation leaves in progress past the limit is
// cancelled; a stalled update is failed but the stack is left alone.
func TestStalledRolloutTimesOut(t *testing.T) {
	stallPollInterval = 50 * time.Millisecond
	t.Cleanup(func() { stallPollInterval = 10 * time.Second })
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.images.digest = "sha256:img"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	if d.RolloutStatus != domain.PhaseRunning {
		t.Fatalf("rollout should be running: %+v", d)
	}
	h.svc.tick(ctx)
	if d := h.latest(t, app.ID); d.FinishedAt != nil {
		t.Fatal("a fresh rollout must not time out")
	}
	// Age the deployment past the limit.
	h.store.mu.Lock()
	aged := h.store.deps[d.ID]
	aged.StartedAt = time.Now().Add(-rolloutTimeout - time.Minute)
	h.store.deps[d.ID] = aged
	h.store.mu.Unlock()
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || !strings.Contains(d.StackEvent, "cancelled") || !strings.Contains(d.StackEvent, "retried automatically") || len(h.stacks.deleted) != 1 {
		t.Fatalf("stalled creation should be cancelled: %+v deleted=%v", d, h.stacks.deleted)
	}
	// Once the stack is gone, one retry with the same image is queued.
	h.stacks.setStatus(awsx.StackStatus{State: awsx.StackMissing})
	deadline := time.Now().Add(15 * time.Second)
	var retry domain.Deployment
	for time.Now().Before(deadline) {
		if deps, _ := h.store.ListInProgress(ctx); len(deps) == 1 {
			retry = deps[0]
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if retry.ID == "" || retry.CommitMessage != stallRetryMessage || retry.ImageURI != d.ImageURI || retry.BuildStatus != domain.PhaseSkipped {
		t.Fatalf("expected one automatic retry with the same image: %+v", retry)
	}
	// The retry stalling too is final.
	h.stacks.setStatus(awsx.StackStatus{State: awsx.StackInProgress, Raw: "CREATE_IN_PROGRESS"})
	h.svc.tick(ctx)
	h.store.mu.Lock()
	r := h.store.deps[retry.ID]
	r.StartedAt = time.Now().Add(-rolloutTimeout - time.Minute)
	h.store.deps[retry.ID] = r
	h.store.mu.Unlock()
	h.svc.tick(ctx)
	if r := h.store.deps[retry.ID]; r.Status() != domain.StatusFailed || !strings.Contains(r.StackEvent, "retry stalled too") {
		t.Fatalf("second stall should be final: %+v", r)
	}

	// An update: failed, stack untouched.
	h2 := newHarness(t)
	app2 := h2.createApp(t, false)
	h2.images.digest = "sha256:img"
	h2.svc.tick(ctx)
	h2.svc.tick(ctx)
	h2.stacks.status = awsx.StackStatus{State: awsx.StackInProgress, Raw: "UPDATE_IN_PROGRESS"}
	d2 := h2.latest(t, app2.ID)
	h2.store.mu.Lock()
	aged2 := h2.store.deps[d2.ID]
	aged2.StartedAt = time.Now().Add(-rolloutTimeout - time.Minute)
	h2.store.deps[d2.ID] = aged2
	h2.store.mu.Unlock()
	h2.svc.tick(ctx)
	d2 = h2.latest(t, app2.ID)
	if d2.Status() != domain.StatusFailed || !strings.Contains(d2.StackEvent, "previous version keeps serving") || len(h2.stacks.deleted) != 0 {
		t.Fatalf("stalled update should fail without deleting: %+v deleted=%v", d2, h2.stacks.deleted)
	}
}

// While a rollout waits on health checks, the event says what the load
// balancer sees, and the eventual failure keeps that detail.
func TestRolloutExplainsFailingHealthCheck(t *testing.T) {
	h := newHarness(t)
	targets := &fakeTargets{}
	h.clients.Targets = targets
	app := h.createApp(t, false)
	ctx := context.Background()
	h.images.digest = "sha256:img"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	d := h.latest(t, app.ID)
	h.store.mu.Lock()
	aged := h.store.deps[d.ID]
	aged.StartedAt = time.Now().Add(-2 * time.Minute)
	h.store.deps[d.ID] = aged
	h.store.mu.Unlock()
	h.stacks.resourceID = "arn:tg"
	targets.health = awsx.TargetHealth{Unhealthy: 1, Reason: "Target.ResponseCodeMismatch", Description: "Health checks failed with these codes: [404]"}
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if !strings.Contains(d.StackEvent, "answered 404 (not found)") || !strings.HasPrefix(d.StackEvent, "Creating service") {
		t.Fatalf("event should explain the health check: %q", d.StackEvent)
	}
	// The circuit breaker rolls it back: the reason keeps the detail.
	h.stacks.setStatus(awsx.StackStatus{State: awsx.StackInProgress, Raw: "DELETE_IN_PROGRESS", Reason: "Service: Resource handler returned message: circuit breaker triggered"})
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusFailed || !strings.Contains(d.StackEvent, "never became healthy") || !strings.Contains(d.StackEvent, "answered 404") {
		t.Fatalf("failure should carry the health detail: %q", d.StackEvent)
	}
}

func TestHumanHealthWording(t *testing.T) {
	cases := []struct {
		th   awsx.TargetHealth
		want string
	}{
		{awsx.TargetHealth{Healthy: 1}, ""},
		{awsx.TargetHealth{Initial: 1}, ""},
		{awsx.TargetHealth{Unhealthy: 1, Reason: "Target.ResponseCodeMismatch", Description: "Health checks failed with these codes: [503]"}, "answered 503, so the app is failing"},
		{awsx.TargetHealth{Unhealthy: 1, Reason: "Target.ResponseCodeMismatch", Description: "Health checks failed with these codes: [302]"}, "without redirecting"},
		{awsx.TargetHealth{Unhealthy: 1, Reason: "Target.Timeout", Description: "Request timed out"}, "listening on port 8080"},
	}
	for _, c := range cases {
		if got := humanHealth(c.th, "/healthz", 8080); !strings.Contains(got, c.want) {
			t.Errorf("%+v: got %q, want %q", c.th, got, c.want)
		}
	}
}

func TestHumanFailureMatchesCloudFormationCircuitBreakerText(t *testing.T) {
	raw := `Service: Resource handler returned message: "Error occurred during operation 'ECS Deployment Circuit Breaker was triggered'."`
	if got := humanFailure(raw, "Airstrip"); !strings.Contains(got, "never became healthy") {
		t.Fatalf("got %q", got)
	}
}

func pushEvent(sha, msg string) ghapp.PushEvent {
	var ev ghapp.PushEvent
	ev.Ref = "refs/heads/main"
	ev.After = sha
	ev.Repository.ID = 7
	ev.Repository.FullName = "acme/demo"
	ev.Repository.DefaultBranch = "main"
	ev.HeadCommit.Message = msg
	return ev
}

// A push during a build cancels the build and deploys the newer commit.
func TestPushDuringBuildSupersedes(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.svc.tick(ctx) // build #1 running
	h.svc.HandlePush(pushEvent("bbb222", "second"))
	first := h.store.deps["dep-"+app.ID+"-1"]
	if first.Status() != domain.StatusFailed || !strings.Contains(first.StackEvent, "Superseded by a newer push") || len(h.build.stopped) != 1 {
		t.Fatalf("first build should be stopped and superseded: %+v stopped=%v", first, h.build.stopped)
	}
	d := h.latest(t, app.ID)
	if d.Number != 2 || d.CommitSHA != "bbb222" || d.Trigger != domain.TriggerPush {
		t.Fatalf("newer push should be deploying: %+v", d)
	}
	if !hasAction(h.auditActions(), "deploy.superseded") {
		t.Fatal("supersede must be audited")
	}
}

// A push during a rollout waits, then deploys as soon as the rollout ends.
func TestPushDuringRolloutIsQueued(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx) // rolling out
	h.svc.HandlePush(pushEvent("ccc333", "third"))
	if got, _ := h.store.GetAppByID(ctx, app.ID); got.PendingSHA != "ccc333" {
		t.Fatalf("push should be queued: %+v", got)
	}
	if len(h.store.deps) != 1 {
		t.Fatal("no second deployment while the rollout runs")
	}
	h.stacks.setStatus(awsx.StackStatus{State: awsx.StackComplete})
	h.svc.tick(ctx) // live, then the queued push starts
	d := h.latest(t, app.ID)
	if d.Number != 2 || d.CommitSHA != "ccc333" || d.FinishedAt != nil {
		t.Fatalf("queued push should deploy after the rollout: %+v", d)
	}
	if got, _ := h.store.GetAppByID(ctx, app.ID); got.PendingSHA != "" {
		t.Fatal("pending push must be cleared once started")
	}
}

func TestCancelBuildAndRollouts(t *testing.T) {
	ctx := context.Background()
	// A running build.
	h := newHarness(t)
	app := h.createApp(t, false)
	h.svc.tick(ctx)
	d, err := h.svc.Cancel(ctx, actor, app, h.latest(t, app.ID))
	if err != nil || d.Status() != domain.StatusFailed || !strings.Contains(d.StackEvent, "Cancelled by "+actor.Email) || len(h.build.stopped) != 1 {
		t.Fatalf("cancel build: %v %+v", err, d)
	}
	if _, err := h.svc.Cancel(ctx, actor, app, d); !errors.Is(err, ErrNotInProgress) {
		t.Fatalf("cancelling a finished deployment: %v", err)
	}

	// A first creation rolling out: the stack is deleted.
	h2 := newHarness(t)
	app2 := h2.createApp(t, false)
	h2.images.digest = "sha256:x"
	h2.svc.tick(ctx)
	h2.svc.tick(ctx)
	d2, err := h2.svc.Cancel(ctx, actor, app2, h2.latest(t, app2.ID))
	if err != nil || !strings.Contains(d2.StackEvent, "half-made stack") || len(h2.stacks.deleted) != 1 {
		t.Fatalf("cancel creation: %v %+v deleted=%v", err, d2, h2.stacks.deleted)
	}
	// The next deploy waits until the delete has finished.
	h2.stacks.setStatus(awsx.StackStatus{State: awsx.StackInProgress, Raw: "DELETE_IN_PROGRESS"})
	if _, err := h2.svc.Trigger(ctx, app2, domain.TriggerManual, actor.Email, "abc123", "again", "sha256:x"); err != nil {
		t.Fatal(err)
	}
	h2.svc.tick(ctx)
	if d := h2.latest(t, app2.ID); d.StackEvent != waitingForCleanup || len(h2.stacks.deployed) != 1 {
		t.Fatalf("should wait for the delete: %+v deployed=%v", d, h2.stacks.deployed)
	}
	h2.stacks.setStatus(awsx.StackStatus{State: awsx.StackMissing})
	h2.svc.tick(ctx)
	if len(h2.stacks.deployed) != 2 {
		t.Fatal("should deploy once the old stack is gone")
	}

	// An update rolling out: CloudFormation is asked to roll back.
	h3 := newHarness(t)
	app3 := h3.createApp(t, false)
	h3.images.digest = "sha256:y"
	h3.svc.tick(ctx)
	h3.svc.tick(ctx)
	h3.stacks.setStatus(awsx.StackStatus{State: awsx.StackComplete})
	h3.svc.tick(ctx) // live; app active
	live, _ := h3.store.GetAppByID(ctx, app3.ID)
	if _, err := h3.svc.Trigger(ctx, live, domain.TriggerManual, actor.Email, "abc123", "again", "sha256:y"); err != nil {
		t.Fatal(err)
	}
	h3.stacks.setStatus(awsx.StackStatus{State: awsx.StackInProgress, Raw: "UPDATE_IN_PROGRESS"})
	h3.svc.tick(ctx)
	d3, err := h3.svc.Cancel(ctx, actor, live, h3.latest(t, app3.ID))
	if err != nil || !strings.Contains(d3.StackEvent, "rolling back to the previous version") || len(h3.stacks.cancelled) != 1 || len(h3.stacks.deleted) != 0 {
		t.Fatalf("cancel update: %v %+v cancelled=%v deleted=%v", err, d3, h3.stacks.cancelled, h3.stacks.deleted)
	}
}

// An app with a database is handed the RDS certificate bundle so Node's pg
// verifies the connection; a Dockerfile app is not, since its layout is its own.
func TestDatabaseAppsGetTheCABundle(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	app := h.createApp(t, true)
	h.images.digest = "sha256:x"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	if tmpl := h.stacks.templates[0]; !strings.Contains(tmpl, "NODE_EXTRA_CA_CERTS") || !strings.Contains(tmpl, rdsBundleInImage) {
		t.Fatal("buildpack app with a database should get NODE_EXTRA_CA_CERTS")
	}
	docker := app
	docker.Builder = domain.BuilderDockerfile
	if caBundlePath(docker) != "" {
		t.Fatal("dockerfile apps decide their own layout")
	}
	none := app
	none.HasDatabase = false
	if caBundlePath(none) != "" {
		t.Fatal("no database, no bundle")
	}
}

// TestPausingRedeploysTheStack covers a bug that let an app keep serving after
// it was paused: UpdateApp compared the new size with the app *after* the new
// values were assigned, so the comparison was always false, no redeploy was
// triggered, and the running task was never stopped. The app said "Paused"
// while its URL kept answering.
func TestPausingRedeploysTheStack(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	app := h.createApp(t, false)
	// Drive the first deployment to live: build, rollout, complete.
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:feed"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	h.svc.tick(ctx)
	if d := h.latest(t, app.ID); d.Status() != domain.StatusLive {
		t.Fatalf("setup: app should be live, got %+v", d)
	}
	app, _ = h.store.GetAppByID(ctx, app.ID)

	zero := 0
	if _, err := h.svc.UpdateApp(ctx, actor, app, UpdateAppInput{Replicas: &zero}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	stored, _ := h.store.GetAppByID(ctx, app.ID)
	if stored.Replicas != 0 {
		t.Fatalf("replicas not stored: %d", stored.Replicas)
	}
	d := h.only(t) // the redeploy that carries the new desired count to ECS
	if d.Trigger != domain.TriggerManual || d.ImageURI == "" {
		t.Fatalf("pausing must redeploy the live image, got %+v", d)
	}
	if got := h.svc.spec(stored, d.ImageURI, nil, nil).Replicas; got != 0 {
		t.Fatalf("the rendered stack still asks for %d tasks", got)
	}
}

// CodeBuild's phases fold into the four slices the deployment row, the
// span and the metric name; no phases means no line.
func TestBuildSlices(t *testing.T) {
	if got := buildTiming(buildSlices(nil)); got != "" {
		t.Fatalf("no phases: %q", got)
	}
	slices := buildSlices([]awsx.BuildPhase{
		{Name: "SUBMITTED"}, {Name: "QUEUED", Seconds: 3}, {Name: "PROVISIONING", Seconds: 20}, {Name: "DOWNLOAD_SOURCE", Seconds: 1},
		{Name: "INSTALL", Seconds: 5}, {Name: "PRE_BUILD", Seconds: 4}, {Name: "BUILD", Seconds: 30}, {Name: "POST_BUILD", Seconds: 6}, {Name: "UPLOAD_ARTIFACTS", Seconds: 1}, {Name: "FINALIZING", Seconds: 1},
	})
	want := []buildSlice{{"machine", 23}, {"setup", 10}, {"build", 30}, {"after", 8}}
	if len(slices) != len(want) {
		t.Fatalf("slices: %+v", slices)
	}
	for i := range want {
		if slices[i] != want[i] {
			t.Fatalf("slice %d: got %+v want %+v", i, slices[i], want[i])
		}
	}
	if got := buildTiming(slices); got != "build 30 s · scan and upload 8 s · setup 10 s · waited 23 s for a machine" {
		t.Fatalf("line: %q", got)
	}
}

// The telemetry backend's metadata database is issued once at boot and its
// connection string kept in SSM; a later boot re-applies the same password
// rather than rotating it.
func TestSetupTelemetryStore(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.svc.SetupTelemetryStore(ctx); err != nil || len(h.db.created) != 0 {
		t.Fatalf("without a telemetry host nothing happens: %v %v", err, h.db.created)
	}
	h.svc.cfg.TelemetryHost = "openobserve.airstrip-sandbox.local"
	h.svc.cfg.SSMTelemetryRoot = "/airstrip/sandbox/telemetry"
	_ = h.svc.aws.SSM.PutSecure(ctx, "/airstrip/sandbox/telemetry/meta-dsn", "PLACEHOLDER", nil)
	if err := h.svc.SetupTelemetryStore(ctx); err != nil {
		t.Fatal(err)
	}
	first, _ := h.svc.aws.SSM.GetSecure(ctx, "/airstrip/sandbox/telemetry/meta-dsn")
	if !strings.HasPrefix(first, "postgresql://airstrip_telemetry:") || passwordIn(first) == "" {
		t.Fatalf("stored string: %q", first)
	}
	if err := h.svc.SetupTelemetryStore(ctx); err != nil {
		t.Fatal(err)
	}
	again, _ := h.svc.aws.SSM.GetSecure(ctx, "/airstrip/sandbox/telemetry/meta-dsn")
	if again != first || len(h.db.created) != 2 {
		t.Fatalf("second boot should keep the password and re-apply it: %q created=%v", again, h.db.created)
	}
	if passwordIn("PLACEHOLDER") != "" || passwordIn("") != "" || passwordIn("::bad") != "" {
		t.Fatal("placeholders and junk carry no password")
	}
}
