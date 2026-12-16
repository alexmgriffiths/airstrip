package domains

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

// --- fakes -------------------------------------------------------------------

type memStore struct {
	mu      sync.Mutex
	apps    map[string]domain.App
	domains map[string]domain.AppDomain // by domain
	audit   []domain.AuditEvent
}

func newMemStore(apps ...domain.App) *memStore {
	m := &memStore{apps: map[string]domain.App{}, domains: map[string]domain.AppDomain{}}
	for _, a := range apps {
		m.apps[a.ID] = a
	}
	return m
}

func (m *memStore) GetAppByID(_ context.Context, id string) (domain.App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.apps[id]
	if !ok {
		return domain.App{}, store.ErrNotFound
	}
	return a, nil
}

func (m *memStore) CreateAppDomain(_ context.Context, d *domain.AppDomain) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.domains[d.Domain]; ok {
		return store.ErrConflict
	}
	m.domains[d.Domain] = *d
	return nil
}

func (m *memStore) UpdateAppDomain(_ context.Context, d domain.AppDomain) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.domains[d.Domain]
	if !ok || cur.AppID != d.AppID {
		return store.ErrNotFound
	}
	m.domains[d.Domain] = d
	return nil
}

func (m *memStore) DeleteAppDomain(_ context.Context, appID, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.domains[name]
	if !ok || cur.AppID != appID {
		return store.ErrNotFound
	}
	delete(m.domains, name)
	return nil
}

func (m *memStore) GetAppDomain(_ context.Context, appID, name string) (domain.AppDomain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.domains[name]
	if !ok || cur.AppID != appID {
		return domain.AppDomain{}, store.ErrNotFound
	}
	return cur, nil
}

func (m *memStore) ListAppDomains(_ context.Context, appID string) ([]domain.AppDomain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.AppDomain
	for _, d := range m.domains {
		if d.AppID == appID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memStore) ListAppDomainsInProgress(context.Context) ([]domain.AppDomain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.AppDomain
	for _, d := range m.domains {
		if d.Status == domain.DomainPending || d.Status == domain.DomainIssuing {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memStore) ActiveAppDomains(_ context.Context, appID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, d := range m.domains {
		if d.AppID == appID && d.Status == domain.DomainActive {
			out = append(out, d.Domain)
		}
	}
	return out, nil
}

func (m *memStore) Audit(_ context.Context, ev domain.AuditEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = append(m.audit, ev)
	return nil
}

func (m *memStore) actions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, ev := range m.audit {
		out = append(out, ev.Action)
	}
	return out
}

// fakeTenants remembers what was created and answers Get with a
// certificate state the test sets.
type fakeTenants struct {
	mu        sync.Mutex
	created   []awsx.TenantSpec
	updated   map[string]awsx.TenantSpec
	deleted   []string
	cert      string // what Get reports for every tenant
	createErr error
	n         int
}

func (f *fakeTenants) Create(_ context.Context, spec awsx.TenantSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return "", f.createErr
	}
	f.n++
	f.created = append(f.created, spec)
	return "tenant-" + string(rune('0'+f.n)), nil
}
func (f *fakeTenants) Update(_ context.Context, id string, spec awsx.TenantSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updated == nil {
		f.updated = map[string]awsx.TenantSpec{}
	}
	f.updated[id] = spec
	return nil
}
func (f *fakeTenants) Get(_ context.Context, id string) (awsx.TenantInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cert == "gone" {
		return awsx.TenantInfo{}, awsx.ErrNotFound
	}
	return awsx.TenantInfo{ID: id, Certificate: f.cert, CertificateArn: "arn:cert:" + id}, nil
}
func (f *fakeTenants) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return nil
}

// --- harness -----------------------------------------------------------------

type harness struct {
	svc       *Service
	store     *memStore
	tenants   *fakeTenants
	redeploys []string
	published []string
	unpub     []string
}

func newHarness(t *testing.T, apps ...domain.App) *harness {
	t.Helper()
	h := &harness{store: newMemStore(apps...), tenants: &fakeTenants{cert: "pending-validation"}}
	cfg := config.Config{
		PlatformName: "airstrip", ProductName: "Airstrip", BaseDomain: "airstrip.test", Stage: "sandbox", PublicURL: "https://airstrip.airstrip.test",
		CDNSitesBucket: "sites", CDNKeyValueStoreArn: "arn:kvs", CDNConnectionGroupID: "cg-1",
		CDNStaticDistribution: "E1", CDNServerlessDistribution: "E2", CDNContainerDistribution: "E3", CDNCertArn: "arn:wildcard",
	}
	h.svc = New(cfg, h.store, h.tenants, slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.svc.TenantSpec = func(_ context.Context, app domain.App, host string) (awsx.TenantSpec, error) {
		return awsx.TenantSpec{Name: "dom-" + host, DistributionID: "E3", Domains: []string{host}, ManagedCertificate: true, Parameters: map[string]string{}}, nil
	}
	h.svc.Redeploy = func(_ context.Context, appID string) error {
		h.redeploys = append(h.redeploys, appID)
		return nil
	}
	h.svc.Publish = func(_ context.Context, _ domain.App, host string) error {
		h.published = append(h.published, host)
		return nil
	}
	h.svc.Unpublish = func(_ context.Context, host string) error {
		h.unpub = append(h.unpub, host)
		return nil
	}
	return h
}

var (
	webApp = domain.App{ID: "app-1", WorkspaceID: "ws-1", Name: "shop", Slug: "shop-7f3k", Kind: domain.AppKindWeb, Notify: false, Runtime: domain.RuntimeContainer}
	admin  = domain.User{ID: "u-1", Email: "alex@example.com", WorkspaceID: "ws-1", Role: domain.RoleAdmin}
)

// --- tests -------------------------------------------------------------------

func TestAddValidatesAndLimits(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, webApp, domain.App{ID: "app-job", WorkspaceID: "ws-1", Name: "nightly", Slug: "nightly-1a2b", Kind: domain.AppKindJob})

	for _, bad := range []string{"", "https://x.example.com", "x.example.com/", "*.example.com", "example", "shop.airstrip.test", "under.shop.airstrip.test"} {
		if _, err := h.svc.Add(ctx, admin, webApp, bad); !errors.Is(err, domain.ErrBadDomain) {
			t.Fatalf("%q: want ErrBadDomain, got %v", bad, err)
		}
	}
	job, _ := h.store.GetAppByID(ctx, "app-job")
	if _, err := h.svc.Add(ctx, admin, job, "cron.example.com"); !errors.Is(err, ErrNotWeb) {
		t.Fatalf("job app: want ErrNotWeb, got %v", err)
	}

	d, err := h.svc.Add(ctx, admin, webApp, "  WWW.Example.COM ")
	if err != nil {
		t.Fatal(err)
	}
	if d.Domain != "www.example.com" || d.Status != domain.DomainPending {
		t.Fatalf("stored %+v", d)
	}
	if _, err := h.svc.Add(ctx, admin, webApp, "www.example.com"); !errors.Is(err, ErrTaken) {
		t.Fatalf("duplicate: want ErrTaken, got %v", err)
	}
	for _, n := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		if _, err := h.svc.Add(ctx, admin, webApp, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.Add(ctx, admin, webApp, "d.example.com"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("fifth domain: want ErrTooMany, got %v", err)
	}

	blocked := newHarness(t, webApp)
	blocked.svc.Gate = func(context.Context, string) (bool, string, string) {
		return true, "no_card", "Add a payment method first."
	}
	var be *BlockedError
	if _, err := blocked.svc.Add(ctx, admin, webApp, "pay.example.com"); !errors.As(err, &be) || be.Reason != "no_card" {
		t.Fatalf("gate: want BlockedError, got %v", err)
	}
	if !strings.Contains(strings.Join(h.store.actions(), ","), "domain.add") {
		t.Fatal("add should be audited")
	}
}

// The watcher: a pending domain becomes a tenant with a managed
// certificate; while the certificate waits the message says what to point
// where; once issued the domain is active, published at the edge and the
// container app is redeployed so its listener rule matches it.
func TestWatcherMakesTenantAndActivates(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, webApp)
	if _, err := h.svc.Add(ctx, admin, webApp, "www.example.com"); err != nil {
		t.Fatal(err)
	}

	h.svc.Tick(ctx)
	d, _ := h.store.GetAppDomain(ctx, webApp.ID, "www.example.com")
	if d.Status != domain.DomainIssuing || d.TenantID != "tenant-1" {
		t.Fatalf("after first tick: %+v", d)
	}
	if len(h.tenants.created) != 1 || !h.tenants.created[0].ManagedCertificate || h.tenants.created[0].Domains[0] != "www.example.com" {
		t.Fatalf("tenant: %+v", h.tenants.created)
	}
	if !strings.Contains(d.Message, "shop-7f3k.airstrip.test") {
		t.Fatalf("message should name the target: %q", d.Message)
	}
	if len(h.redeploys) != 0 {
		t.Fatal("nothing to redeploy while the certificate is pending")
	}

	h.tenants.cert = "issued"
	h.svc.Tick(ctx)
	d, _ = h.store.GetAppDomain(ctx, webApp.ID, "www.example.com")
	if d.Status != domain.DomainActive || d.ActivatedAt == nil || d.Message != "" || d.CertificateArn == "" {
		t.Fatalf("after issue: %+v", d)
	}
	if len(h.redeploys) != 1 || h.redeploys[0] != webApp.ID {
		t.Fatalf("redeploys: %v", h.redeploys)
	}
	if len(h.published) != 1 || h.published[0] != "www.example.com" {
		t.Fatalf("published: %v", h.published)
	}
	hosts, _ := h.svc.ActiveHosts(ctx, webApp.ID)
	if len(hosts) != 1 || hosts[0] != "www.example.com" {
		t.Fatalf("active hosts: %v", hosts)
	}
	if !strings.Contains(strings.Join(h.store.actions(), ","), "domain.active") {
		t.Fatal("activation should be audited")
	}

	// Removing deletes the tenant, forgets the edge entry and redeploys.
	if err := h.svc.Remove(ctx, admin, webApp, "www.example.com"); err != nil {
		t.Fatal(err)
	}
	if len(h.tenants.deleted) != 1 || h.tenants.deleted[0] != "tenant-1" {
		t.Fatalf("tenant delete: %v", h.tenants.deleted)
	}
	if len(h.unpub) != 1 || len(h.redeploys) != 2 {
		t.Fatalf("remove: unpub=%v redeploys=%v", h.unpub, h.redeploys)
	}
	if _, err := h.store.GetAppDomain(ctx, webApp.ID, "www.example.com"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("row should be gone")
	}
}

// A certificate that times out or fails, or a tenant removed by hand,
// leaves the domain failed with a reason; a tenant that cannot be created
// stays pending with the error visible and is retried.
func TestWatcherFailures(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ cert, want string }{
		{"validation-timed-out", "72 hours"},
		{"failed", "declined"},
		{"gone", "removed from the edge"},
	} {
		h := newHarness(t, webApp)
		if _, err := h.svc.Add(ctx, admin, webApp, "www.example.com"); err != nil {
			t.Fatal(err)
		}
		h.svc.Tick(ctx) // pending -> issuing (tenant made)
		h.tenants.cert = c.cert
		h.svc.Tick(ctx)
		d, _ := h.store.GetAppDomain(ctx, webApp.ID, "www.example.com")
		if d.Status != domain.DomainFailed || !strings.Contains(d.Message, c.want) {
			t.Fatalf("%s: %+v", c.cert, d)
		}
		if len(h.redeploys) != 0 {
			t.Fatalf("%s: a failed domain must not redeploy", c.cert)
		}
	}

	h := newHarness(t, webApp)
	h.tenants.createErr = errors.New("RateExceeded")
	if _, err := h.svc.Add(ctx, admin, webApp, "www.example.com"); err != nil {
		t.Fatal(err)
	}
	h.svc.Tick(ctx)
	d, _ := h.store.GetAppDomain(ctx, webApp.ID, "www.example.com")
	if d.Status != domain.DomainPending || !strings.Contains(d.Message, "retrying") {
		t.Fatalf("create failure: %+v", d)
	}
	h.tenants.createErr = nil
	h.svc.Tick(ctx)
	if d, _ = h.store.GetAppDomain(ctx, webApp.ID, "www.example.com"); d.Status != domain.DomainIssuing {
		t.Fatalf("retry: %+v", d)
	}
}

// A serverless app's domain tenants follow the app when its origin changes.
// Deleting an app removes every domain tenant it had, active or not, so
// the domains can be added to another app; the edge forgets each host.
func TestRemoveTenantsForgetsEveryDomain(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, webApp)
	for _, n := range []string{"www.example.com", "shop.example.com"} {
		if _, err := h.svc.Add(ctx, admin, webApp, n); err != nil {
			t.Fatal(err)
		}
	}
	h.svc.Tick(ctx) // tenants made, domains issuing
	if _, err := h.svc.Add(ctx, admin, webApp, "pending.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.RemoveTenants(ctx, webApp.ID); err != nil {
		t.Fatal(err)
	}
	if len(h.tenants.deleted) != 2 {
		t.Fatalf("both tenants should be deleted: %v", h.tenants.deleted)
	}
	if len(h.unpub) != 3 {
		t.Fatalf("every host should be forgotten at the edge: %v", h.unpub)
	}
}

func TestRefreshTenantsFollowsTheApp(t *testing.T) {
	ctx := context.Background()
	app := webApp
	app.Runtime = domain.RuntimeServerless
	h := newHarness(t, app)
	if _, err := h.svc.Add(ctx, admin, app, "www.example.com"); err != nil {
		t.Fatal(err)
	}
	h.svc.Tick(ctx)
	if err := h.svc.RefreshTenants(ctx, app, "E2", map[string]string{"serverHost": "abc.lambda-url.us-east-1.on.aws"}); err != nil {
		t.Fatal(err)
	}
	spec, ok := h.tenants.updated["tenant-1"]
	if !ok || spec.DistributionID != "E2" || spec.Parameters["serverHost"] == "" {
		t.Fatalf("refresh: %+v", spec)
	}
	// A serverless app has no listener rule: activation publishes, never redeploys.
	h.tenants.cert = "issued"
	h.svc.Tick(ctx)
	if len(h.redeploys) != 0 || len(h.published) != 1 {
		t.Fatalf("serverless activation: redeploys=%v published=%v", h.redeploys, h.published)
	}
}
