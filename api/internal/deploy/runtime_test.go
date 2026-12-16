package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/ghapp"
)

// --- edge fakes -----------------------------------------------------------------

// fakeTenants remembers each tenant as last written, so Get answers the
// way CloudFront would and a sync can see nothing changed.
type fakeTenants struct {
	mu      sync.Mutex
	created []awsx.TenantSpec
	updated []awsx.TenantSpec
	deleted []string
	specs   map[string]awsx.TenantSpec
}

func (f *fakeTenants) Create(_ context.Context, spec awsx.TenantSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, spec)
	id := "tenant-" + string(rune('0'+len(f.created)))
	if f.specs == nil {
		f.specs = map[string]awsx.TenantSpec{}
	}
	f.specs[id] = spec
	return id, nil
}
func (f *fakeTenants) Update(_ context.Context, id string, spec awsx.TenantSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updated = append(f.updated, spec)
	f.specs[id] = spec
	return nil
}
func (f *fakeTenants) Get(_ context.Context, id string) (awsx.TenantInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	spec, ok := f.specs[id]
	if !ok {
		return awsx.TenantInfo{}, awsx.ErrNotFound
	}
	info := awsx.TenantInfo{ID: id, DistributionID: spec.DistributionID, Parameters: spec.Parameters}
	for _, d := range spec.Domains {
		info.Domains = append(info.Domains, awsx.TenantDomain{Domain: d, Active: true})
	}
	return info, nil
}
func (f *fakeTenants) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return nil
}

type fakeKV struct {
	mu   sync.Mutex
	keys map[string]string
}

func (f *fakeKV) Put(_ context.Context, k, v string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[k] = v
	return nil
}
func (f *fakeKV) Delete(_ context.Context, k string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.keys, k)
	return nil
}

type fakeSites struct {
	mu      sync.Mutex
	objects map[string][]byte
	deleted []string
}

func (f *fakeSites) Exists(_ context.Context, _, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.objects[key]
	return ok, nil
}
func (f *fakeSites) Get(_ context.Context, _, key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[key]
	if !ok {
		return nil, awsx.ErrNotFound
	}
	return b, nil
}
func (f *fakeSites) DeletePrefix(_ context.Context, _, prefix string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, prefix)
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) {
			delete(f.objects, k)
		}
	}
	return nil
}
func (f *fakeSites) ListPrefixes(context.Context, string, string) ([]string, error) { return nil, nil }

type fakeFunctions struct {
	releaseError error
	mu           sync.Mutex
	exists       bool
	updated      []string // name:key
	env          map[string]map[string]string
	invoked      []string
}

func (f *fakeFunctions) Exists(context.Context, string) (bool, error) { return f.exists, nil }
func (f *fakeFunctions) UpdateCode(_ context.Context, name, _, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updated = append(f.updated, name+":"+key)
	return nil
}
func (f *fakeFunctions) SetEnv(_ context.Context, name string, env map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.env == nil {
		f.env = map[string]map[string]string{}
	}
	if f.env[name] == nil {
		f.env[name] = map[string]string{}
	}
	for k, v := range env {
		f.env[name][k] = v
	}
	return nil
}
func (f *fakeFunctions) Invoke(_ context.Context, name string, _ []byte) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invoked = append(f.invoked, name)
	return nil, nil
}

type fakeServices struct {
	mu         sync.Mutex
	taskDef    string
	registered []string
	updates    []string
	rollout    awsx.RolloutState
}

func (f *fakeServices) TaskDefinition(context.Context, string, string) (string, error) {
	return f.taskDef, nil
}
func (f *fakeServices) RegisterWithImage(_ context.Context, _, image, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.registered = append(f.registered, image)
	return "arn:td:new", nil
}
func (f *fakeServices) Update(_ context.Context, _, _, td string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, td)
	f.rollout.TaskDefinition = td
	return nil
}
func (f *fakeServices) Rollout(context.Context, string, string) (awsx.RolloutState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rollout, nil
}

// withEdge turns a harness into one with the cdn stack deployed.
func (h *harness) withEdge() (*fakeTenants, *fakeKV, *fakeSites, *fakeFunctions, *fakeServices) {
	t, kv, sites, fns, svcs := &fakeTenants{}, &fakeKV{keys: map[string]string{}}, &fakeSites{objects: map[string][]byte{}}, &fakeFunctions{}, &fakeServices{taskDef: "arn:td:1", rollout: awsx.RolloutState{Status: "in-progress"}}
	h.clients.Tenants, h.clients.KeyValues, h.clients.Sites, h.clients.Functions, h.clients.Services = t, kv, sites, fns, svcs
	h.svc.cfg.CDNSitesBucket = "sites"
	h.svc.cfg.CDNKeyValueStoreArn = "arn:kvs"
	h.svc.cfg.CDNConnectionGroupID = "cg-1"
	h.svc.cfg.CDNStaticDistribution = "E1"
	h.svc.cfg.CDNServerlessDistribution = "E2"
	h.svc.cfg.CDNContainerDistribution = "E3"
	h.svc.cfg.CDNCertArn = "arn:wildcard"
	h.svc.cfg.CDNOriginSecretArn = "arn:secret"
	return t, kv, sites, fns, svcs
}

func (h *harness) createRuntimeApp(t *testing.T, rt domain.Runtime, framework string, builder domain.Builder) domain.App {
	t.Helper()
	app, err := h.svc.CreateApp(context.Background(), actor, CreateAppInput{
		Name: "demo", RepoID: 7, Builder: builder, Framework: framework, BuildCommand: "npm run build", OutputDir: "dist",
		Runtime: rt, StaticMode: domain.StaticModeSPA, DetectedRuntime: rt, RuntimeReason: "detected",
	})
	if err != nil {
		t.Fatalf("create %s app: %v", rt, err)
	}
	return app
}

// --- tests --------------------------------------------------------------------

// Without the edge, static and serverless apps cannot be created; a
// container app is what every app was.
func TestRuntimeNeedsTheEdge(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.CreateApp(context.Background(), actor, CreateAppInput{Name: "site", RepoID: 7, Builder: domain.BuilderStatic, Framework: "vite", Runtime: domain.RuntimeStatic}); !errors.Is(err, ErrEdgeUnavailable) {
		t.Fatalf("want ErrEdgeUnavailable, got %v", err)
	}
	app := h.createApp(t, false)
	if app.Runtime != domain.RuntimeContainer {
		t.Fatalf("runtime %q", app.Runtime)
	}
	choices := h.svc.RuntimeChoices("vite", domain.BuilderStatic, domain.AppKindWeb, false)
	if choices[0].OK || choices[2].Runtime != domain.RuntimeContainer || !choices[2].OK {
		t.Fatalf("choices without the edge: %+v", choices)
	}
}

// The runtime table refuses what cannot fit: serverless without an
// adapter, static without files, anything but container with Redis.
func TestRuntimeValidation(t *testing.T) {
	h := newHarness(t)
	h.withEdge()
	ctx := context.Background()
	if _, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "goapp", RepoID: 7, Builder: domain.BuilderBuildpacks, Framework: "go", Runtime: domain.RuntimeServerless}); err == nil || !strings.Contains(err.Error(), "adapter") {
		t.Fatalf("go serverless: %v", err)
	}
	if _, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "backend", RepoID: 7, Builder: domain.BuilderBuildpacks, Framework: "node", Runtime: domain.RuntimeStatic}); err == nil || !strings.Contains(err.Error(), "server") {
		t.Fatalf("node static: %v", err)
	}
	if _, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "nextapp", RepoID: 7, Builder: domain.BuilderBuildpacks, Framework: "next", Runtime: domain.RuntimeServerless, WantCache: true}); err == nil || !strings.Contains(err.Error(), "Redis") {
		t.Fatalf("serverless with redis: %v", err)
	}
	if _, err := h.svc.CreateApp(ctx, actor, CreateAppInput{Name: "site", RepoID: 7, Builder: domain.BuilderStatic, Framework: "vite", Runtime: domain.RuntimeStatic, WantDatabase: true}); !errors.Is(err, ErrNoServer) {
		t.Fatalf("static with database: %v", err)
	}
}

// A static site: the build uploads files, the rollout is one edge entry,
// and nothing is created in ECR or CloudFormation. Pausing republishes the
// entry as paused; deleting removes the entry, the tenant and the files.
func TestStaticDeployIsAnEdgeEntry(t *testing.T) {
	h := newHarness(t)
	tenants, kv, sites, _, _ := h.withEdge()
	ctx := context.Background()
	app := h.createRuntimeApp(t, domain.RuntimeStatic, "vite", domain.BuilderStatic)
	if len(h.images.repos) != 0 {
		t.Fatal("a static app needs no image repository")
	}
	if len(tenants.created) != 1 || tenants.created[0].DistributionID != "E1" || tenants.created[0].CertificateArn != "arn:wildcard" {
		t.Fatalf("tenant: %+v", tenants.created)
	}
	h.svc.tick(ctx)
	env := h.build.started[0]
	if env["RUNTIME"] != "static" || env["STATIC_MODE"] != "spa" || env["SITES_BUCKET"] != "sites" || env["ARTIFACT_KEY"] != app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"" {
		t.Fatalf("build env: %v", env)
	}
	// Build done, files in place with a manifest. CodeBuild's phases land
	// on the deployment as one line about where the time went.
	sites.objects[app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/manifest.json"] = []byte(`{}`)
	sites.objects[app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/routes.json"] = []byte(`["/index.html"]`)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded, LogGroup: "g", LogStream: "s", Phases: []awsx.BuildPhase{
		{Name: "SUBMITTED", Seconds: 0}, {Name: "QUEUED", Seconds: 2}, {Name: "PROVISIONING", Seconds: 29}, {Name: "DOWNLOAD_SOURCE", Seconds: 1},
		{Name: "INSTALL", Seconds: 8}, {Name: "PRE_BUILD", Seconds: 3}, {Name: "BUILD", Seconds: 41}, {Name: "POST_BUILD", Seconds: 7}, {Name: "FINALIZING", Seconds: 1},
	}}
	h.logs.grep = []string{`BUILD_OUTPUT {"line":"214 files · 3.1 MB"}`}
	h.svc.tick(ctx)
	d := h.only(t)
	if d.BuildStatus != domain.PhaseSucceeded || d.Artifact != app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"" || d.ImageURI != "" || d.Output != "214 files · 3.1 MB · build 41 s · scan and upload 8 s · setup 12 s · waited 31 s for a machine" {
		t.Fatalf("after build: %+v", d)
	}
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusLive || d.StackEvent != "Live" {
		t.Fatalf("after publish: %+v", d)
	}
	if len(h.stacks.deployed) != 0 {
		t.Fatal("a static site has no stack")
	}
	var entry edgeEntry
	_ = json.Unmarshal([]byte(kv.keys[app.Slug+".airstrip.test"]), &entry)
	if entry.Runtime != "static" || entry.Artifact != app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"" || entry.Mode != "spa" || entry.Paused {
		t.Fatalf("edge entry: %+v", entry)
	}

	// Redeploying the same commit reuses the files.
	app, _ = h.store.GetAppByID(ctx, app.ID)
	if _, err := h.svc.DeployHead(ctx, actor, app); err != nil {
		t.Fatal(err)
	}
	h.svc.tick(ctx)
	if d = h.latest(t, app.ID); d.BuildStatus != domain.PhaseSkipped || d.Artifact == "" {
		t.Fatalf("reuse: %+v", d)
	}
	h.svc.tick(ctx)

	// Pausing: zero instances republishes the entry as paused.
	zero := 0
	if _, err := h.svc.UpdateApp(ctx, actor, app, UpdateAppInput{Replicas: &zero}); err != nil {
		t.Fatal(err)
	}
	h.svc.tick(ctx)
	_ = json.Unmarshal([]byte(kv.keys[app.Slug+".airstrip.test"]), &entry)
	if !entry.Paused {
		t.Fatalf("paused entry: %+v", entry)
	}

	// Variables and a database make no sense without a server.
	if err := h.svc.SetEnv(ctx, actor, app, map[string]string{"A": "1"}); err != nil {
		t.Fatalf("env on static: %v", err)
	}

	// Publishing again and again never rewrites a tenant that already
	// matches: the deploys above created it once and left it alone.
	if len(tenants.updated) != 0 {
		t.Fatalf("an unchanged tenant should not be updated: %+v", tenants.updated)
	}

	// Delete: entry, tenant, custom-domain tenants and files go. The image
	// repository delete is asked for whatever the app runs as (it may have
	// been a container once); a missing repository is not an error.
	var domainsRemoved []string
	h.svc.RemoveDomainTenants = func(_ context.Context, appID string) error {
		domainsRemoved = append(domainsRemoved, appID)
		return nil
	}
	app, _ = h.store.GetAppByID(ctx, app.ID)
	if err := h.svc.DeleteApp(ctx, actor, app); err != nil {
		t.Fatal(err)
	}
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.svc.tick(ctx)
	if _, ok := kv.keys[app.Slug+".airstrip.test"]; ok {
		t.Fatal("edge entry should be gone")
	}
	if len(tenants.deleted) != 1 || len(sites.deleted) == 0 || len(h.images.deleted) != 1 || len(domainsRemoved) != 1 {
		t.Fatalf("cleanup: tenants=%v sites=%v images=%v domains=%v", tenants.deleted, sites.deleted, h.images.deleted, domainsRemoved)
	}
}

// A tenant is written once and then only when something about it changes;
// a tenant CloudFront has lost is made again.
func TestSyncTenantWritesOnlyChanges(t *testing.T) {
	h := newHarness(t)
	tenants, _, _, _, _ := h.withEdge()
	ctx := context.Background()
	app := h.createRuntimeApp(t, domain.RuntimeServerless, "next", domain.BuilderBuildpacks)
	app, _ = h.store.GetAppByID(ctx, app.ID)
	for i := 0; i < 3; i++ {
		if err := h.svc.SyncTenant(ctx, app); err != nil {
			t.Fatal(err)
		}
	}
	if len(tenants.created) != 1 || len(tenants.updated) != 0 {
		t.Fatalf("unchanged: created=%d updated=%d", len(tenants.created), len(tenants.updated))
	}
	// The stack comes up: its function URL is a new origin parameter.
	h.stacks.outputs = map[string]string{"ServerUrl": "https://abc.lambda-url.us-east-1.on.aws/"}
	if err := h.svc.SyncTenant(ctx, app); err != nil {
		t.Fatal(err)
	}
	if len(tenants.updated) != 1 || tenants.updated[0].Parameters["serverHost"] != "abc.lambda-url.us-east-1.on.aws" {
		t.Fatalf("origin change should update: %+v", tenants.updated)
	}
	if err := h.svc.SyncTenant(ctx, app); err != nil {
		t.Fatal(err)
	}
	if len(tenants.updated) != 1 {
		t.Fatal("a second sync with the same origin should be a no-op")
	}
	// Gone at CloudFront: recreated, and the app remembers the new id.
	delete(tenants.specs, app.TenantID)
	if err := h.svc.SyncTenant(ctx, app); err != nil {
		t.Fatal(err)
	}
	a, _ := h.store.GetAppByID(ctx, app.ID)
	if len(tenants.created) != 2 || a.TenantID == app.TenantID {
		t.Fatalf("lost tenant should be recreated: created=%d id=%s", len(tenants.created), a.TenantID)
	}
}

// A site that used to run as a container keeps nothing running: its
// stack is retired once the files are published.
func TestStaticRolloutRetiresTheStack(t *testing.T) {
	h := newHarness(t)
	_, _, sites, _, _ := h.withEdge()
	ctx := context.Background()
	app := h.createRuntimeApp(t, domain.RuntimeStatic, "vite", domain.BuilderStatic)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "UPDATE_COMPLETE"}
	h.svc.tick(ctx)
	sites.objects[app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/manifest.json"] = []byte(`{}`)
	sites.objects[app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/routes.json"] = []byte(`["/index.html"]`)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	if d := h.latest(t, app.ID); d.Status() != domain.StatusLive {
		t.Fatalf("publish: %+v", d)
	}
	if len(h.stacks.deleted) != 1 || !hasAction(h.auditActions(), "stack.retired") {
		t.Fatalf("stack should be retired: deleted=%v", h.stacks.deleted)
	}
}

// A serverless app: the first deployment creates the stack (which carries
// the artifact), then publishes; the next one with the same shape swaps the
// function code directly and never touches CloudFormation.
func TestServerlessDeployCreatesStackThenSwapsCode(t *testing.T) {
	h := newHarness(t)
	tenants, kv, sites, fns, _ := h.withEdge()
	ctx := context.Background()
	app := h.createRuntimeApp(t, domain.RuntimeServerless, "next", domain.BuilderBuildpacks)
	if tenants.created[0].DistributionID != "E2" || tenants.created[0].Parameters["serverHost"] != placeholderOrigin {
		t.Fatalf("tenant: %+v", tenants.created[0])
	}
	h.svc.tick(ctx)
	if env := h.build.started[0]; env["RUNTIME"] != "serverless" || env["ADAPTER"] != "opennext" {
		t.Fatalf("build env: %v", env)
	}
	sites.objects[app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/manifest.json"] = []byte(`{}`)
	sites.objects[app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/routes.json"] = []byte(`["/index.html"]`)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.svc.tick(ctx) // built
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.svc.tick(ctx) // stack created
	d := h.only(t)
	if d.RolloutStatus != domain.PhaseRunning || d.StackEvent != eventCreatingFns || len(h.stacks.deployed) != 1 {
		t.Fatalf("after stack create: %+v deployed=%v", d, h.stacks.deployed)
	}
	if !strings.Contains(h.stacks.templates[0], app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"/functions/server.zip") || !strings.Contains(h.stacks.templates[0], "AWS::Lambda::Url") {
		t.Fatal("template should carry the artifact and a function URL")
	}
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	h.stacks.outputs = map[string]string{"ServerUrl": "https://abc.lambda-url.us-east-1.on.aws/", "ImageUrl": "https://img.lambda-url.us-east-1.on.aws/"}
	h.svc.tick(ctx)
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusLive {
		t.Fatalf("after stack complete: %+v", d)
	}
	if len(fns.updated) != 4 {
		t.Fatal("each function must prepare an immutable release, then probe the seeded server")
	}
	a, _ := h.store.GetAppByID(ctx, app.ID)
	if a.ShapeHash == "" {
		t.Fatal("shape hash should be recorded")
	}
	// The tenant now points at the function URL.
	last := tenants.updated[len(tenants.updated)-1]
	if last.Parameters["serverHost"] != "abc.lambda-url.us-east-1.on.aws" || last.Parameters["imageHost"] != "img.lambda-url.us-east-1.on.aws" {
		t.Fatalf("tenant params: %+v", last.Parameters)
	}
	var entry edgeEntry
	_ = json.Unmarshal([]byte(kv.keys[app.Slug+".airstrip.test"]), &entry)
	if entry.Runtime != "serverless" || entry.Adapter != "opennext" || entry.Artifact != app.Slug+"/"+h.build.started[0]["BUILD_KEY"]+"" {
		t.Fatalf("entry: %+v", entry)
	}

	fns.updated = nil
	// Second commit, same shape: code swap only.
	fns.exists = true
	h.svc.HandlePush(runtimePush("def456"))
	h.svc.tick(ctx)
	sites.objects[app.Slug+"/"+h.build.started[1]["BUILD_KEY"]+"/manifest.json"] = []byte(`{}`)
	sites.objects[app.Slug+"/"+h.build.started[1]["BUILD_KEY"]+"/routes.json"] = []byte(`["/index.html"]`)
	h.svc.tick(ctx) // built
	h.svc.tick(ctx) // rollout
	d = h.latest(t, app.ID)
	if d.Status() != domain.StatusLive || len(h.stacks.deployed) != 1 {
		t.Fatalf("second deploy: %+v deployed=%v", d, h.stacks.deployed)
	}
	// Each function is prepared and the seeded server is probed again.
	swapped := map[string]bool{}
	for _, u := range fns.updated {
		swapped[u] = true
	}
	if len(fns.updated) != 4 || !swapped["airstrip-app-"+app.Slug+"-server:"+app.Slug+"/"+h.build.started[1]["BUILD_KEY"]+"/functions/server.zip"] || !swapped["airstrip-app-"+app.Slug+"-image:"+app.Slug+"/"+h.build.started[1]["BUILD_KEY"]+"/functions/image.zip"] {
		t.Fatalf("code swaps: %v", fns.updated)
	}
	if fns.env["airstrip-app-"+app.Slug+"-image"]["BUCKET_KEY_PREFIX"] != app.Slug+"/"+h.build.started[1]["BUILD_KEY"]+"/assets" {
		t.Fatalf("image function assets: %v", fns.env)
	}

	// A tier change is a shape change: back through CloudFormation.
	reliable := domain.TierReliable
	if _, err := h.svc.UpdateApp(ctx, actor, a, UpdateAppInput{Tier: &reliable}); err != nil {
		t.Fatal(err)
	}
	h.svc.tick(ctx)
	if len(h.stacks.deployed) != 2 || !strings.Contains(h.stacks.templates[1], "WarmerFunction") {
		t.Fatalf("tier change should update the stack with a warmer: %v", h.stacks.deployed)
	}
}

// A container app whose shape has not changed gets its new image through
// the ECS API, not CloudFormation; the service's rollout is what is
// followed. A shape change (instances) still goes through the stack.
func TestContainerImageOnlyDeployIsDirect(t *testing.T) {
	h := newHarness(t)
	_, _, _, _, svcs := h.withEdge()
	ctx := context.Background()
	app := h.createApp(t, false)
	// First deployment: the stack is created.
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.svc.tick(ctx)
	if len(h.stacks.deployed) != 1 {
		t.Fatalf("first deploy should create the stack: %v", h.stacks.deployed)
	}
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	svcs.rollout = awsx.RolloutState{Status: "completed"}
	h.svc.tick(ctx)
	if d := h.latest(t, app.ID); d.Status() != domain.StatusLive {
		t.Fatalf("first: %+v", d)
	}

	// Second commit: same shape, direct. (The fake registry answers every
	// tag with the current digest, so the build is skipped as a reuse.)
	h.images.digest = "sha256:two"
	svcs.rollout = awsx.RolloutState{Status: "in-progress", Running: 1, Desired: 2}
	h.svc.HandlePush(runtimePush("def456"))
	h.svc.tick(ctx) // build skipped: image "exists"
	h.svc.tick(ctx) // rollout
	d := h.latest(t, app.ID)
	if len(h.stacks.deployed) != 1 || len(svcs.registered) != 1 || !strings.HasSuffix(svcs.registered[0], "@sha256:two") || len(svcs.updates) != 1 {
		t.Fatalf("direct rollout: stacks=%v registered=%v updates=%v", h.stacks.deployed, svcs.registered, svcs.updates)
	}
	if d.RolloutStatus != domain.PhaseRunning {
		t.Fatalf("should be rolling out: %+v", d)
	}
	h.svc.tick(ctx)
	if d = h.latest(t, app.ID); !strings.Contains(d.StackEvent, "1 of 2") {
		t.Fatalf("progress: %q", d.StackEvent)
	}
	svcs.rollout = awsx.RolloutState{Status: "failed", Reason: "ECS Deployment Circuit Breaker was triggered"}
	h.svc.tick(ctx)
	if d = h.latest(t, app.ID); d.Status() != domain.StatusFailed || !strings.Contains(d.StackEvent, "never became healthy") {
		t.Fatalf("breaker: %+v", d)
	}

	// Instances change the shape: CloudFormation again.
	a, _ := h.store.GetAppByID(ctx, app.ID)
	two := 2
	svcs.rollout = awsx.RolloutState{Status: "completed"}
	if _, err := h.svc.UpdateApp(ctx, actor, a, UpdateAppInput{Replicas: &two}); err != nil {
		t.Fatal(err)
	}
	h.svc.tick(ctx)
	if len(h.stacks.deployed) != 2 {
		t.Fatalf("shape change should update the stack: %v", h.stacks.deployed)
	}
}

// A deployment re-detects the runtime: a static app whose repository now
// needs a server moves to a container and says so; a container app that
// could run serverless is only told.
func TestDeploymentReDetectsRuntime(t *testing.T) {
	h := newHarness(t)
	tenants, _, _, _, svcs := h.withEdge()
	ctx := context.Background()
	app := h.createRuntimeApp(t, domain.RuntimeStatic, "vite", domain.BuilderStatic)
	h.gh.fsys = fstest.MapFS{"package.json": &fstest.MapFile{Data: []byte(`{"dependencies":{"express":"4","socket.io":"4"},"scripts":{"start":"node index.js"}}`)}}
	h.svc.tick(ctx)
	a, _ := h.store.GetAppByID(ctx, app.ID)
	if a.Runtime != domain.RuntimeContainer || a.Builder != domain.BuilderBuildpacks || !strings.Contains(a.RuntimeNotice, "runs as a container") || a.RuntimeNoticeAt == nil {
		t.Fatalf("moved app: %+v", a)
	}
	if d := h.only(t); !strings.Contains(d.Output, "Now runs as a container") {
		t.Fatalf("deployment note: %q", d.Output)
	}
	if env := h.build.started[0]; env["RUNTIME"] != "container" {
		t.Fatalf("build should be a container build: %v", env)
	}
	if len(h.images.repos) != 1 {
		t.Fatalf("the container build needs an image repository: %v", h.images.repos)
	}
	// The address stays on the static site until the container serves.
	if len(tenants.updated) != 0 {
		t.Fatalf("tenant should not move before the rollout: %+v", tenants.updated)
	}
	if !hasAction(h.auditActions(), "runtime.moved") {
		t.Fatal("the move should be audited")
	}
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx) // built
	h.stacks.status = awsx.StackStatus{State: awsx.StackMissing}
	h.svc.tick(ctx) // stack created
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete, Raw: "CREATE_COMPLETE"}
	svcs.rollout = awsx.RolloutState{Status: "completed"}
	h.svc.tick(ctx) // live
	if d := h.latest(t, app.ID); d.Status() != domain.StatusLive {
		t.Fatalf("container rollout: %+v", d)
	}
	if len(tenants.updated) != 1 || tenants.updated[0].DistributionID != "E3" {
		t.Fatalf("tenant should move to the container distribution once it serves: %+v", tenants.updated)
	}
	if err := h.svc.DismissRuntimeNotice(ctx, actor, a); err != nil {
		t.Fatal(err)
	}
	if a, _ = h.store.GetAppByID(ctx, app.ID); a.RuntimeNotice != "" {
		t.Fatal("notice should be dismissed")
	}

	// The reverse: a container app whose repository is a plain Next.js app
	// keeps running as a container and is told it could run serverless.
	h2 := newHarness(t)
	h2.withEdge()
	next := h2.createRuntimeApp(t, domain.RuntimeContainer, "next", domain.BuilderBuildpacks)
	h2.gh.fsys = fstest.MapFS{"package.json": &fstest.MapFile{Data: []byte(`{"dependencies":{"next":"15"},"scripts":{"build":"next build","start":"next start"}}`)}}
	h2.svc.tick(ctx)
	a2, _ := h2.store.GetAppByID(ctx, next.ID)
	if a2.Runtime != domain.RuntimeContainer || a2.DetectedRuntime != domain.RuntimeServerless || a2.RuntimeNotice != "" {
		t.Fatalf("offer only: %+v", a2)
	}
	// Settings can take the offer; the live commit is rebuilt for the new runtime.
	choices := h2.svc.RuntimeChoices(a2.Framework, a2.Builder, a2.Kind, a2.HasCache)
	if !choices[1].OK {
		t.Fatalf("serverless should be offered: %+v", choices)
	}
}

func runtimePush(sha string) ghapp.PushEvent {
	var ev ghapp.PushEvent
	ev.Ref, ev.After = "refs/heads/main", sha
	ev.Repository.ID, ev.Repository.FullName, ev.Repository.DefaultBranch = 7, "acme/demo", "main"
	ev.Installation.ID = 42
	return ev
}

func (f *fakeFunctions) Release(ctx context.Context, name, bucket, key, release string, env map[string]string, health, secret string) (string, error) {
	if f.releaseError != nil {
		return "", f.releaseError
	}
	if err := f.UpdateCode(ctx, name, bucket, key); err != nil {
		return "", err
	}
	if err := f.SetEnv(ctx, name, env); err != nil {
		return "", err
	}
	return name + "-" + release + ".lambda-url.us-east-1.on.aws", nil
}
