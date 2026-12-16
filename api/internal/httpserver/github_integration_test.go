package httpserver

// The workspace's GitHub installation routes through the real router:
// admins only, the detach guard, the setup redirect, and the operator
// listing and attach. Skipped unless AIRSTRIP_TEST_DATABASE_URL is set.

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/domain"
)

func TestIntegrationGitHubInstallations(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	op := e.user("op", true)
	if err := e.st.AddMember(ctx, alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}
	if err := e.st.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 42, WorkspaceID: alice.WorkspaceID, AccountLogin: "acme", AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}

	// Members are refused; the owner sees the installation. Without a
	// configured App there is no install link.
	if code, _, _ := e.do(bobInAlice, "GET", "/api/v1/workspace/github", nil); code != 403 {
		t.Fatalf("member on workspace/github: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "DELETE", "/api/v1/workspace/github/42", nil); code != 403 {
		t.Fatalf("member detaching: %d", code)
	}
	var page struct {
		AppSlug       string `json:"appSlug"`
		InstallURL    string `json:"installUrl"`
		Installations []struct {
			ID          int64  `json:"id"`
			Account     string `json:"account"`
			AccountType string `json:"accountType"`
			Repos       int    `json:"repos"`
			Suspended   bool   `json:"suspended"`
		} `json:"installations"`
	}
	code, body, _ := e.do(as(alice), "GET", "/api/v1/workspace/github", nil)
	_ = json.Unmarshal(body, &page)
	if code != 200 || page.InstallURL != "" || len(page.Installations) != 1 || page.Installations[0].ID != 42 || page.Installations[0].Account != "acme" || page.Installations[0].Repos != 0 {
		t.Fatalf("owner's github page: %d %s", code, body)
	}

	// An app deploying through the installation blocks the detach with the names.
	echo := e.app(alice.WorkspaceID, alice.ID, "echo", 1) // InstallationID 7 in the helper
	if err := e.st.SetAppInstallation(ctx, echo.ID, 42); err != nil {
		t.Fatal(err)
	}
	var conflict struct {
		Error string   `json:"error"`
		Apps  []string `json:"apps"`
	}
	code, body, _ = e.do(as(alice), "DELETE", "/api/v1/workspace/github/42", nil)
	_ = json.Unmarshal(body, &conflict)
	if code != 409 || conflict.Error == "" || len(conflict.Apps) != 1 || conflict.Apps[0] != "echo" {
		t.Fatalf("detach with a dependent app: %d %s", code, body)
	}
	// Another workspace's installation is not found from here.
	if err := e.st.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 43, WorkspaceID: bob.WorkspaceID, AccountLogin: "bob", AccountType: "User"}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.do(as(alice), "DELETE", "/api/v1/workspace/github/43", nil); code != 404 {
		t.Fatalf("detaching another workspace's installation: %d", code)
	}
	// Once the app is gone the detach goes through and is audited.
	if err := e.st.DeleteApp(ctx, echo.ID); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := e.do(as(alice), "DELETE", "/api/v1/workspace/github/42", nil); code != 204 {
		t.Fatalf("detach: %d %s", code, body)
	}
	if in, err := e.st.GetInstallation(ctx, 42); err != nil || in.WorkspaceID != "" {
		t.Fatalf("installation should be unattached: %+v %v", in, err)
	}
	if evs, _ := e.st.ListAuditByAction(ctx, alice.WorkspaceID, "github.detached", 5); len(evs) != 1 || evs[0].Detail["installation"] != float64(42) {
		t.Fatalf("github.detached audit row: %+v", evs)
	}

	// The setup redirect: a bad state still lands on the Workspace page and
	// attaches nothing; a good one attaches the installation and audits it.
	code, _, resp := e.do(nil, "GET", "/setup/github/installed?installation_id=42&setup_action=install&state=nope", nil)
	if code != 303 || resp.Header.Get("Location") != "http://airstrip.test/workspace#github" {
		t.Fatalf("bad state redirect: %d %s", code, resp.Header.Get("Location"))
	}
	if in, _ := e.st.GetInstallation(ctx, 42); in.WorkspaceID != "" {
		t.Fatal("a bad state must not attach")
	}
	state := e.sessions.SignState(alice.WorkspaceID, time.Hour)
	code, _, resp = e.do(nil, "GET", "/setup/github/installed?installation_id=42&setup_action=install&state="+url.QueryEscape(state), nil)
	if code != 303 || !strings.HasSuffix(resp.Header.Get("Location"), "/workspace#github") {
		t.Fatalf("good state redirect: %d %s", code, resp.Header.Get("Location"))
	}
	if in, _ := e.st.GetInstallation(ctx, 42); in.WorkspaceID != alice.WorkspaceID || in.AccountLogin != "acme" {
		t.Fatalf("good state should attach and keep the account: %+v", in)
	}
	if evs, _ := e.st.ListAuditByAction(ctx, alice.WorkspaceID, "github.installed", 5); len(evs) != 1 || evs[0].ActorEmail != "github" {
		t.Fatalf("github.installed audit row: %+v", evs)
	}
	// A brand-new installation id with a good state is recorded bare
	// (GitHub is not reachable here; the webhook fills it in).
	state = e.sessions.SignState(bob.WorkspaceID, time.Hour)
	e.do(nil, "GET", "/setup/github/installed?installation_id=77&setup_action=install&state="+url.QueryEscape(state), nil)
	if in, err := e.st.GetInstallation(ctx, 77); err != nil || in.WorkspaceID != bob.WorkspaceID {
		t.Fatalf("new installation from the redirect: %+v %v", in, err)
	}
	// An expired state is a bad state.
	expired := auth.NewSessions("0123456789abcdef0123456789abcdef", false).SignState(alice.WorkspaceID, -time.Minute)
	e.do(nil, "GET", "/setup/github/installed?installation_id=78&setup_action=install&state="+url.QueryEscape(expired), nil)
	if _, err := e.st.GetInstallation(ctx, 78); err == nil {
		t.Fatal("an expired state must not attach")
	}

	// Operators: everyone else is 403; the listing carries workspace names;
	// attaching an orphan works, an unknown workspace is 404.
	if err := e.st.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 44, AccountLogin: "orphan"}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.do(as(alice), "GET", "/api/v1/operator/github/installations", nil); code != 403 {
		t.Fatalf("non-operator listing: %d", code)
	}
	if code, _, _ := e.do(as(alice), "PUT", "/api/v1/operator/github/installations/44", map[string]any{"workspaceId": alice.WorkspaceID}); code != 403 {
		t.Fatalf("non-operator attach: %d", code)
	}
	var rows []struct {
		ID            int64  `json:"id"`
		WorkspaceID   string `json:"workspaceId"`
		WorkspaceName string `json:"workspaceName"`
	}
	code, body, _ = e.do(as(op), "GET", "/api/v1/operator/github/installations", nil)
	_ = json.Unmarshal(body, &rows)
	if code != 200 || len(rows) != 4 {
		t.Fatalf("operator listing: %d %s", code, body)
	}
	for _, row := range rows {
		if row.ID == 42 && row.WorkspaceName != "alice" {
			t.Fatalf("listing should name the workspace: %+v", row)
		}
		if row.ID == 44 && row.WorkspaceID != "" {
			t.Fatalf("orphan should be unattached: %+v", row)
		}
	}
	if code, _, _ := e.do(as(op), "PUT", "/api/v1/operator/github/installations/44", map[string]any{"workspaceId": "nope"}); code != 404 {
		t.Fatalf("attach to an unknown workspace: %d", code)
	}
	if code, _, _ := e.do(as(op), "PUT", "/api/v1/operator/github/installations/999", map[string]any{"workspaceId": alice.WorkspaceID}); code != 404 {
		t.Fatalf("attach an unknown installation: %d", code)
	}
	code, body, _ = e.do(as(op), "PUT", "/api/v1/operator/github/installations/44", map[string]any{"workspaceId": alice.WorkspaceID})
	if code != 200 || !strings.Contains(string(body), `"workspaceName":"alice"`) {
		t.Fatalf("operator attach: %d %s", code, body)
	}
	if in, _ := e.st.GetInstallation(ctx, 44); in.WorkspaceID != alice.WorkspaceID {
		t.Fatalf("operator attach not stored: %+v", in)
	}
}
