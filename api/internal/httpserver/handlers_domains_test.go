package httpserver

// The custom-domain routes through the real router against a real Postgres:
// the admin ring on writes, validation, the per-app ceiling, the duplicate
// rule and the billing gate. AWS is faked. Skipped unless
// AIRSTRIP_TEST_DATABASE_URL is set.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/domains"
	"airstrip/api/internal/egress"
	"airstrip/api/internal/ghapp"
)

// stubTenants is the edge: every tenant is created at once and its
// certificate stays pending.
type stubTenants struct{}

func (stubTenants) Create(context.Context, awsx.TenantSpec) (string, error) { return "tenant-1", nil }
func (stubTenants) Update(context.Context, string, awsx.TenantSpec) error   { return nil }
func (stubTenants) Get(_ context.Context, id string) (awsx.TenantInfo, error) {
	return awsx.TenantInfo{ID: id, Certificate: "pending-validation"}, nil
}
func (stubTenants) Delete(context.Context, string) error { return nil }

// withDomains rebuilds the env's router with a domains service behind it.
func withDomains(t *testing.T, e *testEnv) *domains.Service {
	t.Helper()
	cfg := config.Config{Stage: "local", Local: true, PublicURL: "http://airstrip.test", PlatformName: "airstrip", ProductName: "Airstrip", BaseDomain: "airstrip.test", SessionSecret: "0123456789abcdef0123456789abcdef", AlbListenerArn: "arn:listener",
		CDNSitesBucket: "sites", CDNKeyValueStoreArn: "arn:kvs", CDNConnectionGroupID: "cg-1", CDNStaticDistribution: "E1", CDNServerlessDistribution: "E2", CDNContainerDistribution: "E3", CDNCertArn: "arn:wildcard"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	signIn := auth.NewGitHub("id", "secret", cfg.PublicURL, nil, e.sessions, e.st, log)
	dep := deploy.New(cfg, e.st, noGitHub{}, nil, nil, log)
	dom := domains.New(cfg, e.st, stubTenants{}, log)
	dom.TenantSpec = dep.DomainTenantSpec
	gh, _ := ghapp.New("", "")
	srv := New(cfg, log, Deps{Store: e.st, Deploy: dep, Egress: egress.New(cfg, e.st, nil, log), Domains: dom, GitHub: gh, SignIn: signIn, Sessions: e.sessions})
	e.handler = srv.Handler()
	return dom
}

func TestIntegrationDomains(t *testing.T) {
	e := newTestEnv(t)
	dom := withDomains(t, e)
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	shop := e.app(alice.WorkspaceID, alice.ID, "shop", 1)
	if err := e.st.AddMember(context.Background(), alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}

	// Empty to start; members can read.
	code, body, _ := e.do(bobInAlice, "GET", "/api/v1/apps/shop/domains", nil)
	if code != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("empty list: %d %s", code, body)
	}
	// Members cannot add or remove.
	if code, _, _ := e.do(bobInAlice, "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": "www.example.com"}); code != 403 {
		t.Fatalf("member add: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "DELETE", "/api/v1/apps/shop/domains/www.example.com", nil); code != 403 {
		t.Fatalf("member remove: %d", code)
	}
	// Invalid names are 400 with a plain reason.
	for _, bad := range []string{"", "shop.airstrip.test", "*.example.com", "https://www.example.com", "example"} {
		code, body, _ := e.do(as(alice), "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": bad})
		if code != 400 || !strings.Contains(string(body), `"error"`) {
			t.Fatalf("bad domain %q: %d %s", bad, code, body)
		}
	}
	// An owner adds one: 201 with the row and the route record.
	var d struct {
		Domain  string `json:"domain"`
		Status  string `json:"status"`
		Message string `json:"message"`
		Records []struct {
			Type, Name, Value, Purpose string
		} `json:"records"`
		ActivatedAt *string `json:"activatedAt"`
	}
	code, body, _ = e.do(as(alice), "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": "WWW.Example.com"})
	_ = json.Unmarshal(body, &d)
	if code != 201 || d.Domain != "www.example.com" || d.Status != "pending" || d.ActivatedAt != nil {
		t.Fatalf("add: %d %s", code, body)
	}
	if len(d.Records) != 1 || d.Records[0].Type != "CNAME" || d.Records[0].Name != "www.example.com" || d.Records[0].Value != shop.Slug+".airstrip.test" || d.Records[0].Purpose != "route" {
		t.Fatalf("records: %+v", d.Records)
	}
	// The same name again, on this or any app, is a conflict.
	if code, _, _ := e.do(as(alice), "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": "www.example.com"}); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	e.app(bob.WorkspaceID, bob.ID, "other", 2)
	if code, _, _ := e.do(as(bob), "POST", "/api/v1/apps/other/domains", map[string]string{"domain": "www.example.com"}); code != 409 {
		t.Fatalf("duplicate elsewhere: %d", code)
	}
	// Up to the ceiling, then 400.
	for _, n := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		if code, body, _ := e.do(as(alice), "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": n}); code != 201 {
			t.Fatalf("add %s: %d %s", n, code, body)
		}
	}
	code, body, _ = e.do(as(alice), "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": "e.example.com"})
	if code != 400 || !strings.Contains(string(body), "up to 4 custom domains") {
		t.Fatalf("over the ceiling: %d %s", code, body)
	}
	// Once the certificate is requested, the list carries the validation record too.
	dom.Tick(context.Background())
	var list []struct {
		Domain  string `json:"domain"`
		Status  string `json:"status"`
		Records []struct {
			Name, Purpose string
		} `json:"records"`
	}
	code, body, _ = e.do(as(alice), "GET", "/api/v1/apps/shop/domains", nil)
	_ = json.Unmarshal(body, &list)
	if code != 200 || len(list) != 4 || list[0].Domain != "www.example.com" || list[0].Status != "issuing" {
		t.Fatalf("list: %d %s", code, body)
	}
	// The stub's certificate has no validation record yet: still one record.
	if len(list[0].Records) != 1 {
		t.Fatalf("records before validation: %+v", list[0].Records)
	}
	// Billing can block adding more: 402 with the reason.
	dom.Gate = func(context.Context, string) (bool, string, string) {
		return true, "past_due", "Settle the outstanding invoice to add domains."
	}
	if err := e.st.DeleteAppDomain(context.Background(), shop.ID, "c.example.com"); err != nil {
		t.Fatal(err)
	}
	code, body, _ = e.do(as(alice), "POST", "/api/v1/apps/shop/domains", map[string]string{"domain": "c.example.com"})
	if code != 402 || !strings.Contains(string(body), `"reason":"past_due"`) || !strings.Contains(string(body), "invoice") {
		t.Fatalf("gated: %d %s", code, body)
	}
	dom.Gate = nil
	// Remove: 204, then 404.
	if code, _, _ := e.do(as(alice), "DELETE", "/api/v1/apps/shop/domains/WWW.example.com", nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if code, _, _ := e.do(as(alice), "DELETE", "/api/v1/apps/shop/domains/www.example.com", nil); code != 404 {
		t.Fatalf("remove again: %d", code)
	}
	// Another workspace's app does not exist for the caller.
	if code, _, _ := e.do(as(bob), "GET", "/api/v1/apps/shop/domains", nil); code != 404 {
		t.Fatalf("cross-workspace: %d", code)
	}
}
