package httpserver

// Billing routes through the real router against a real Postgres: the
// member / admin / operator rings, the not-configured answers, the cap,
// the operator's exemption, `tier` on the App, and a 402 from create and
// deploy when the gate blocks. Skipped unless AIRSTRIP_TEST_DATABASE_URL
// points at a scratch database (it is wiped).

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/billing"
	"airstrip/api/internal/config"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/egress"
	"airstrip/api/internal/ghapp"
)

// gatedEnv is a test env whose deploy service carries a fake billing gate.
type gatedEnv struct {
	*testEnv
	dep *deploy.Service
}

func newGatedEnv(t *testing.T) *gatedEnv {
	t.Helper()
	base := newTestEnv(t)
	cfg := config.Config{Stage: "local", Local: true, PublicURL: "http://airstrip.test", PlatformName: "airstrip", ProductName: "Airstrip", BaseDomain: "airstrip.test", SessionSecret: "0123456789abcdef0123456789abcdef", BillingMinimumUSD: 5}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	signIn := auth.NewGitHub("id", "secret", cfg.PublicURL, nil, base.sessions, base.st, log)
	dep := deploy.New(cfg, base.st, noGitHub{}, nil, nil, log)
	gh, _ := ghapp.New("", "")
	srv := New(cfg, log, Deps{Store: base.st, Deploy: dep, Egress: egress.New(cfg, base.st, nil, log), GitHub: gh, SignIn: signIn, Sessions: base.sessions})
	base.handler = srv.Handler()
	return &gatedEnv{testEnv: base, dep: dep}
}

func TestIntegrationBillingRoutes(t *testing.T) {
	e := newGatedEnv(t)
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	op := e.user("op", true)
	if err := e.st.AddMember(context.Background(), alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}

	// Not configured: GET says so for every member, status ok, defaults.
	var b struct {
		Configured     bool    `json:"configured"`
		Status         string  `json:"status"`
		PaymentMethod  *any    `json:"paymentMethod"`
		CapUSD         int     `json:"capUSD"`
		MinimumUSD     float64 `json:"minimumUSD"`
		MonthToDateUSD float64 `json:"monthToDateUSD"`
		PublishableKey string  `json:"publishableKey"`
	}
	code, body, _ := e.do(bobInAlice, "GET", "/api/v1/workspace/billing", nil)
	_ = json.Unmarshal(body, &b)
	if code != 200 || b.Configured || b.Status != "ok" || b.PaymentMethod != nil || b.CapUSD != 25 || b.MinimumUSD != 5 || b.MonthToDateUSD != 0 || b.PublishableKey != "" {
		t.Fatalf("billing for a member: %d %s", code, body)
	}
	if !strings.Contains(string(body), `"paymentMethod":null`) {
		t.Fatalf("paymentMethod must be an explicit null: %s", body)
	}
	if code, _, _ := e.do(nil, "GET", "/api/v1/workspace/billing", nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	// Admin-only routes: a member is 403; the owner gets 409 while Stripe is not set up.
	for _, rt := range []struct{ method, path string }{{"POST", "/api/v1/workspace/billing/setup-intent"}, {"POST", "/api/v1/workspace/billing/payment-method"}} {
		if code, _, _ := e.do(bobInAlice, rt.method, rt.path, map[string]string{"paymentMethodId": "pm_1"}); code != 403 {
			t.Fatalf("member on %s: %d", rt.path, code)
		}
		code, body, _ := e.do(as(alice), rt.method, rt.path, map[string]string{"paymentMethodId": "pm_1"})
		if code != 409 || !strings.Contains(string(body), "billing is not set up for this Airstrip deployment") {
			t.Fatalf("owner on %s without Stripe: %d %s", rt.path, code, body)
		}
	}
	// The cap works without Stripe, within bounds.
	if code, _, _ := e.do(bobInAlice, "PUT", "/api/v1/workspace/billing/cap", map[string]int{"capUSD": 50}); code != 403 {
		t.Fatalf("member sets cap: %d", code)
	}
	for _, bad := range []int{4, 10001, 0} {
		if code, _, _ := e.do(as(alice), "PUT", "/api/v1/workspace/billing/cap", map[string]int{"capUSD": bad}); code != 400 {
			t.Fatalf("cap %d: %d", bad, code)
		}
	}
	if code, _, _ := e.do(as(alice), "PUT", "/api/v1/workspace/billing/cap", map[string]string{}); code != 400 {
		t.Fatalf("cap missing: %d", code)
	}
	code, body, _ = e.do(as(alice), "PUT", "/api/v1/workspace/billing/cap", map[string]int{"capUSD": 50})
	_ = json.Unmarshal(body, &b)
	if code != 200 || b.CapUSD != 50 {
		t.Fatalf("set cap: %d %s", code, body)
	}
	evs, _ := e.st.ListAuditByAction(context.Background(), alice.WorkspaceID, "billing.cap_changed", 10)
	if len(evs) != 1 || evs[0].ActorEmail != "alice@example.com" || evs[0].Detail["capUSD"] != float64(50) {
		t.Fatalf("cap audit: %+v", evs)
	}
	// Operator exemption: operators only, unknown workspace is 404, audited.
	if code, _, _ := e.do(as(alice), "PUT", "/api/v1/operator/workspaces/"+alice.WorkspaceID+"/billing", map[string]bool{"exempt": true}); code != 403 {
		t.Fatalf("non-operator exempts: %d", code)
	}
	if code, _, _ := e.do(as(op), "PUT", "/api/v1/operator/workspaces/nope/billing", map[string]bool{"exempt": true}); code != 404 {
		t.Fatalf("exempt unknown workspace: %d", code)
	}
	if code, _, _ := e.do(as(op), "PUT", "/api/v1/operator/workspaces/"+alice.WorkspaceID+"/billing", map[string]string{}); code != 400 {
		t.Fatalf("exempt missing: %d", code)
	}
	code, body, _ = e.do(as(op), "PUT", "/api/v1/operator/workspaces/"+alice.WorkspaceID+"/billing", map[string]bool{"exempt": true})
	if code != 200 {
		t.Fatalf("exempt: %d %s", code, body)
	}
	wb, _ := e.st.GetWorkspaceBilling(context.Background(), alice.WorkspaceID)
	if !wb.Exempt || wb.CapUSD != 50 {
		t.Fatalf("stored billing: %+v", wb)
	}
	if evs, _ := e.st.ListAuditByAction(context.Background(), alice.WorkspaceID, "billing.exempt", 10); len(evs) != 1 || evs[0].ActorEmail != "op@example.com" {
		t.Fatalf("exempt audit: %+v", evs)
	}

	// tier on the App: standard by default, settable through PATCH, validated.
	e.app(alice.WorkspaceID, alice.ID, "echo", 1)
	var app struct {
		Tier string `json:"tier"`
	}
	code, body, _ = e.do(as(alice), "GET", "/api/v1/apps/echo", nil)
	_ = json.Unmarshal(body, &app)
	if code != 200 || app.Tier != "standard" {
		t.Fatalf("default tier: %d %s", code, body)
	}
	if code, body, _ := e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]string{"tier": "gold"}); code != 400 || !strings.Contains(string(body), "tier must be standard or reliable") {
		t.Fatalf("bad tier: %d %s", code, body)
	}
	code, body, _ = e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]string{"tier": "reliable"})
	_ = json.Unmarshal(body, &app)
	if code != 200 || app.Tier != "reliable" {
		t.Fatalf("set tier: %d %s", code, body)
	}
	if got, _ := e.st.GetAppByName(context.Background(), alice.WorkspaceID, "echo"); got.Tier != domain.TierReliable {
		t.Fatalf("stored tier: %q", got.Tier)
	}
}

func TestIntegrationBillingGateAnswers402(t *testing.T) {
	e := newGatedEnv(t)
	alice := e.user("alice", false)
	e.app(alice.WorkspaceID, alice.ID, "echo", 1)

	e.dep.Gate = func(context.Context, string) (bool, string, string) {
		return true, "no_card", "Add a payment card in Workspace › Billing before creating or deploying apps."
	}
	var out struct {
		Error  string `json:"error"`
		Reason string `json:"reason"`
	}
	code, body, _ := e.do(as(alice), "POST", "/api/v1/apps", map[string]any{"name": "newapp", "repoId": 1, "builder": "buildpacks"})
	_ = json.Unmarshal(body, &out)
	if code != 402 || out.Reason != "no_card" || !strings.Contains(out.Error, "Add a payment card") {
		t.Fatalf("create while blocked: %d %s", code, body)
	}
	code, body, _ = e.do(as(alice), "POST", "/api/v1/apps/echo/deploy", nil)
	_ = json.Unmarshal(body, &out)
	if code != 402 || out.Reason != "no_card" {
		t.Fatalf("deploy while blocked: %d %s", code, body)
	}
	// Reading and settings that do not deploy are unaffected.
	if code, _, _ := e.do(as(alice), "GET", "/api/v1/apps/echo", nil); code != 200 {
		t.Fatalf("read while blocked: %d", code)
	}
	if code, _, _ := e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]string{"healthPath": "/healthz"}); code != 200 {
		t.Fatalf("settings while blocked: %d", code)
	}

	// With the gate open, the same calls fail for the usual reason
	// (no GitHub App in this test), never 402.
	e.dep.Gate = nil
	if code, _, _ := e.do(as(alice), "POST", "/api/v1/apps", map[string]any{"name": "newapp", "repoId": 1, "builder": "buildpacks"}); code == 402 {
		t.Fatal("open gate must not answer 402")
	}
	if code, _, _ := e.do(as(alice), "POST", "/api/v1/apps/echo/deploy", nil); code == 402 {
		t.Fatal("open gate must not answer 402")
	}

	// A real gate over an empty billing row: configured means no card blocks.
	svc := billing.New(config.Config{ProductName: "Airstrip", StripeSecretKey: "sk_test", StripePublishableKey: "pk_test", BillingMinimumUSD: 5}, e.st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.dep.Gate = billing.NewGate(svc).Hook()
	code, body, _ = e.do(as(alice), "POST", "/api/v1/apps/echo/deploy", nil)
	_ = json.Unmarshal(body, &out)
	if code != 402 || out.Reason != "no_card" {
		t.Fatalf("real gate, no card: %d %s", code, body)
	}
	if err := e.st.SetBillingExempt(context.Background(), alice.WorkspaceID, true); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.do(as(alice), "POST", "/api/v1/apps/echo/deploy", nil); code == 402 {
		t.Fatal("exempt workspace must not be blocked")
	}
}
