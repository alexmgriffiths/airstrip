package httpserver

// The self-serve routes through the real router and a real Postgres:
// deleting a workspace, closing an account, handing ownership over,
// resuming a held database, claiming a GitHub App installation, and the
// per-tier ceilings. Skipped unless AIRSTRIP_TEST_DATABASE_URL is set.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

// audited reports whether the workspace's own trail carries an action.
func (e *testEnv) audited(workspaceID, action string) bool {
	e.t.Helper()
	evs, err := e.st.ListAudit(context.Background(), workspaceID, "", 200)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Action == action {
			return true
		}
	}
	return false
}

func TestIntegrationDeleteWorkspace(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	if err := e.st.AddMember(ctx, alice.WorkspaceID, bob.ID, domain.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}
	echo := e.app(alice.WorkspaceID, alice.ID, "echo", 1)

	// An admin who is not the owner cannot delete it.
	if code, body, _ := e.do(bobInAlice, "DELETE", "/api/v1/workspace", nil); code != 403 || !strings.Contains(string(body), "only an owner") {
		t.Fatalf("admin deleting the workspace: %d %s", code, body)
	}
	// Nor can the owner, while it still has apps.
	code, body, _ := e.do(as(alice), "DELETE", "/api/v1/workspace", nil)
	if code != 409 || !strings.Contains(string(body), "Delete its apps first") {
		t.Fatalf("delete with apps: %d %s", code, body)
	}
	if _, err := e.st.GetWorkspace(ctx, alice.WorkspaceID); err != nil {
		t.Fatalf("the workspace must survive a refused delete: %v", err)
	}

	// An invitation and an installation belong to the workspace too.
	inv := domain.Invite{WorkspaceID: alice.WorkspaceID, Email: "zoe@example.com", Role: domain.RoleMember, InvitedBy: alice.Email}
	_, hash := store.NewInviteToken()
	if err := e.st.CreateInvite(ctx, &inv, hash); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 91, WorkspaceID: alice.WorkspaceID, AccountLogin: "acme"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteApp(ctx, echo.ID); err != nil {
		t.Fatal(err)
	}

	// A second workspace, so there is somewhere to land afterwards.
	code, body, _ = e.do(as(alice), "POST", "/api/v1/workspaces", map[string]string{"name": "Spare"})
	if code != 201 {
		t.Fatalf("second workspace: %d %s", code, body)
	}
	var spare struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(body, &spare)

	var out struct {
		Deleted     string `json:"deleted"`
		WorkspaceID string `json:"workspaceId"`
	}
	code, body, _ = e.do(as(alice), "DELETE", "/api/v1/workspace", nil)
	_ = json.Unmarshal(body, &out)
	if code != 200 || out.Deleted != "alice" || out.WorkspaceID != spare.ID {
		t.Fatalf("delete: %d %s", code, body)
	}
	if _, err := e.st.GetWorkspace(ctx, alice.WorkspaceID); err != store.ErrNotFound {
		t.Fatalf("the workspace is still there: %v", err)
	}
	if _, err := e.st.GetMembership(ctx, alice.WorkspaceID, bob.ID); err != store.ErrNotFound {
		t.Fatalf("membership survived: %v", err)
	}
	if list, err := e.st.ListInvites(ctx, alice.WorkspaceID); err != nil || len(list) != 0 {
		t.Fatalf("invites survived: %v %v", list, err)
	}
	if _, err := e.st.GetInstallation(ctx, 91); err != store.ErrNotFound {
		t.Fatalf("installation survived: %v", err)
	}
	// Bob was left with only his own workspace, and it is what he acts in.
	if u, _ := e.st.GetUser(ctx, bob.ID); u.CurrentWorkspaceID != bob.WorkspaceID {
		t.Fatalf("bob's current workspace: %+v", u)
	}
	// The deletion is on the platform trail even though the workspace is gone.
	evs, err := e.st.ListAudit(ctx, "", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if ev.Action == "workspace.deleted" && ev.WorkspaceID == alice.WorkspaceID {
			found = true
		}
	}
	if !found {
		t.Fatal("no workspace.deleted audit row")
	}
}

func TestIntegrationCloseAccount(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	alice := e.user("alice", false)
	echo := e.app(alice.WorkspaceID, alice.ID, "echo", 1)

	// The only owner of a workspace that has apps, with nobody else in it.
	var refusal struct {
		Error      string   `json:"error"`
		Workspaces []string `json:"workspaces"`
	}
	code, body, _ := e.do(as(alice), "DELETE", "/api/v1/me", nil)
	_ = json.Unmarshal(body, &refusal)
	if code != 409 || len(refusal.Workspaces) != 1 || refusal.Workspaces[0] != "alice" ||
		!strings.Contains(refusal.Error, "Transfer ownership or delete these workspaces first") {
		t.Fatalf("close with apps: %d %s", code, body)
	}
	if _, err := e.st.GetUser(ctx, alice.ID); err != nil {
		t.Fatalf("the account must survive a refused close: %v", err)
	}

	// With the app gone the workspace goes with the account.
	if err := e.st.DeleteApp(ctx, echo.ID); err != nil {
		t.Fatal(err)
	}
	code, body, resp := e.do(as(alice), "DELETE", "/api/v1/me", nil)
	if code != 204 {
		t.Fatalf("close: %d %s", code, body)
	}
	cleared := false
	for _, c := range resp.Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("the session was not cleared: %+v", resp.Cookies())
	}
	if _, err := e.st.GetUser(ctx, alice.ID); err != store.ErrNotFound {
		t.Fatalf("the user is still there: %v", err)
	}
	if _, err := e.st.GetWorkspace(ctx, alice.WorkspaceID); err != store.ErrNotFound {
		t.Fatalf("the workspace is still there: %v", err)
	}

	// A workspace with somebody else in it is handed over, not deleted:
	// the longest-standing admin becomes owner and inherits the apps.
	dave := e.user("dave", false)
	carol := e.user("carol", false)
	erin := e.user("erin", false)
	if err := e.st.AddMember(ctx, dave.WorkspaceID, carol.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddMember(ctx, dave.WorkspaceID, erin.ID, domain.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	kept := e.app(dave.WorkspaceID, dave.ID, "kept", 2)
	if code, body, _ := e.do(as(dave), "DELETE", "/api/v1/me", nil); code != 204 {
		t.Fatalf("close with a co-owner-to-be: %d %s", code, body)
	}
	if m, err := e.st.GetMembership(ctx, dave.WorkspaceID, erin.ID); err != nil || m.Role != domain.RoleOwner {
		t.Fatalf("erin should own the workspace now: %+v %v", m, err)
	}
	if a, err := e.st.GetAppByID(ctx, kept.ID); err != nil || a.OwnerID != erin.ID {
		t.Fatalf("the app should have moved to erin: %+v %v", a, err)
	}
	if !e.audited(dave.WorkspaceID, "workspace.owner_promoted") {
		t.Fatal("no workspace.owner_promoted audit row")
	}
}

func TestIntegrationOwnershipTransferAndRecovery(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	if err := e.st.AddMember(ctx, alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}

	// A member cannot make themselves an owner.
	if code, _, _ := e.do(bobInAlice, "PATCH", "/api/v1/workspace/members/"+bob.ID, map[string]string{"role": "owner"}); code != 403 {
		t.Fatalf("member granting ownership: %d", code)
	}
	// The owner hands it over, then steps down.
	if code, body, _ := e.do(as(alice), "PATCH", "/api/v1/workspace/members/"+bob.ID, map[string]string{"role": "owner"}); code != 200 {
		t.Fatalf("promote bob: %d %s", code, body)
	}
	if code, body, _ := e.do(as(alice), "PATCH", "/api/v1/workspace/members/"+alice.ID, map[string]string{"role": "admin"}); code != 200 {
		t.Fatalf("alice steps down: %d %s", code, body)
	}
	if m, _ := e.st.GetMembership(ctx, alice.WorkspaceID, bob.ID); m.Role != domain.RoleOwner {
		t.Fatalf("bob's role: %s", m.Role)
	}
	// Now an admin, alice can no longer change who owns it.
	if code, _, _ := e.do(as(alice), "PATCH", "/api/v1/workspace/members/"+bob.ID, map[string]string{"role": "admin"}); code != 403 {
		t.Fatalf("admin demoting the owner: %d", code)
	}
	// And the only owner cannot demote themselves.
	bobOwner := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}
	if code, body, _ := e.do(bobOwner, "PATCH", "/api/v1/workspace/members/"+bob.ID, map[string]string{"role": "admin"}); code != 409 {
		t.Fatalf("last owner demoting themselves: %d %s", code, body)
	}

	// The last owner leaving hands the workspace to the longest-standing
	// admin rather than leaving it ownerless.
	carol := e.user("carol", false)
	if err := e.st.AddMember(ctx, alice.WorkspaceID, carol.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := e.do(bobOwner, "DELETE", "/api/v1/workspace/members/"+bob.ID, nil); code != 204 {
		t.Fatalf("last owner leaving: %d %s", code, body)
	}
	if m, err := e.st.GetMembership(ctx, alice.WorkspaceID, alice.ID); err != nil || m.Role != domain.RoleOwner {
		t.Fatalf("alice (the admin) should have been promoted: %+v %v", m, err)
	}
	if m, _ := e.st.GetMembership(ctx, alice.WorkspaceID, carol.ID); m.Role != domain.RoleMember {
		t.Fatalf("carol should still be a member: %s", m.Role)
	}
	if !e.audited(alice.WorkspaceID, "workspace.owner_promoted") {
		t.Fatal("no workspace.owner_promoted audit row")
	}

	// The last person in a workspace is told to delete it instead.
	solo := e.user("solo", false)
	code, body, _ := e.do(as(solo), "DELETE", "/api/v1/workspace/members/"+solo.ID, nil)
	if code != 409 || !strings.Contains(string(body), "delete the workspace instead") {
		t.Fatalf("only member leaving: %d %s", code, body)
	}
}

func TestIntegrationDatabaseResumeRing(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	if err := e.st.AddMember(ctx, alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	echo := e.app(alice.WorkspaceID, alice.ID, "echo", 1)
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}

	// Resuming a database is a workspace admin's, not a member's.
	if code, _, _ := e.do(bobInAlice, "POST", "/api/v1/apps/echo/database/resume", nil); code != 403 {
		t.Fatalf("member resuming: %d", code)
	}
	// An app with no database has nothing to resume.
	if code, body, _ := e.do(as(alice), "POST", "/api/v1/apps/echo/database/resume", nil); code != 409 {
		t.Fatalf("resume without a database: %d %s", code, body)
	}
	if err := e.st.SetAppHasDatabase(ctx, echo.ID, true); err != nil {
		t.Fatal(err)
	}
	// This control plane has no database guard running, which is a platform
	// fault and says so rather than sending anyone to us.
	if code, body, _ := e.do(as(alice), "POST", "/api/v1/apps/echo/database/resume", nil); code != 503 {
		t.Fatalf("resume without a guard: %d %s", code, body)
	}
}

func TestIntegrationClaimInstallation(t *testing.T) {
	gh := &fakeGitHubApp{configured: true}
	e := newTestEnvWith(t, gh)
	ctx := context.Background()
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	if err := e.st.AddMember(ctx, alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}

	// One installation on an org alice administers, one on an org she does
	// not, one already attached elsewhere.
	gh.install(77, "acme", "Organization", "alice")
	gh.install(88, "someone-else", "Organization")
	gh.install(99, "bobcorp", "Organization", "bob")
	for _, id := range []int64{77, 88} {
		if err := e.st.UpsertInstallation(ctx, domain.GitHubInstallation{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 99, WorkspaceID: bob.WorkspaceID}); err != nil {
		t.Fatal(err)
	}

	var page struct {
		Claimable []struct {
			ID      int64  `json:"id"`
			Account string `json:"account"`
		} `json:"claimable"`
	}
	code, body, _ := e.do(as(alice), "GET", "/api/v1/workspace/github", nil)
	_ = json.Unmarshal(body, &page)
	if code != 200 || len(page.Claimable) != 1 || page.Claimable[0].ID != 77 || page.Claimable[0].Account != "acme" {
		t.Fatalf("claimable: %d %s", code, body)
	}

	// Members are not offered the page at all, and cannot claim.
	if code, _, _ := e.do(bobInAlice, "POST", "/api/v1/workspace/github/77/claim", nil); code != 403 {
		t.Fatalf("member claiming: %d", code)
	}
	// An installation on an account she does not administer is refused.
	if code, body, _ := e.do(as(alice), "POST", "/api/v1/workspace/github/88/claim", nil); code != 403 || !strings.Contains(string(body), "someone-else") {
		t.Fatalf("claiming someone else's: %d %s", code, body)
	}
	// One that another workspace already has is refused too.
	if code, body, _ := e.do(as(alice), "POST", "/api/v1/workspace/github/99/claim", nil); code != 409 {
		t.Fatalf("claiming an attached installation: %d %s", code, body)
	}
	// Hers attaches, and stops being claimable.
	if code, body, _ := e.do(as(alice), "POST", "/api/v1/workspace/github/77/claim", nil); code != 200 || !strings.Contains(string(body), "acme") {
		t.Fatalf("claim: %d %s", code, body)
	}
	in, err := e.st.GetInstallation(ctx, 77)
	if err != nil || in.WorkspaceID != alice.WorkspaceID || in.AccountLogin != "acme" {
		t.Fatalf("after the claim: %+v %v", in, err)
	}
	if !e.audited(alice.WorkspaceID, "github.claimed") {
		t.Fatal("no github.claimed audit row")
	}
	page.Claimable = nil
	_, body, _ = e.do(as(alice), "GET", "/api/v1/workspace/github", nil)
	_ = json.Unmarshal(body, &page)
	if len(page.Claimable) != 0 {
		t.Fatalf("still claimable after the claim: %s", body)
	}
	// A second claim of the same one says it is already here.
	if code, body, _ := e.do(as(alice), "POST", "/api/v1/workspace/github/77/claim", nil); code != 409 || !strings.Contains(string(body), "already attached to this workspace") {
		t.Fatalf("re-claim: %d %s", code, body)
	}
}

func TestIntegrationTierCeilings(t *testing.T) {
	e := newTestEnv(t)
	alice := e.user("alice", false)
	e.app(alice.WorkspaceID, alice.ID, "echo", 1)

	// The whole tier table is public, so the UI can show what a tier allows.
	var meta struct {
		Limits map[string]struct {
			MaxCPU      int `json:"maxCpu"`
			MaxMemoryMB int `json:"maxMemoryMb"`
			MaxReplicas int `json:"maxReplicas"`
			MaxJobs     int `json:"maxJobs"`
			Database    struct {
				Connections int `json:"connections"`
				StorageGB   int `json:"storageGb"`
			} `json:"database"`
			NextTier string `json:"nextTier"`
		} `json:"limits"`
	}
	code, body, _ := e.do(nil, "GET", "/api/v1/meta", nil)
	_ = json.Unmarshal(body, &meta)
	std, rel := meta.Limits["standard"], meta.Limits["reliable"]
	if code != 200 || std.MaxCPU != 1024 || std.MaxMemoryMB != 2048 || std.MaxReplicas != 2 || std.MaxJobs != 10 ||
		std.Database.Connections != 10 || std.Database.StorageGB != 2 || std.NextTier != "reliable" {
		t.Fatalf("standard tier in meta: %d %s", code, body)
	}
	if rel.MaxCPU != 2048 || rel.MaxMemoryMB != 4096 || rel.MaxReplicas != 4 || rel.MaxJobs != 20 ||
		rel.Database.Connections != 20 || rel.Database.StorageGB != 10 || rel.NextTier != "" {
		t.Fatalf("reliable tier in meta: %s", body)
	}

	var app struct {
		Tier   string `json:"tier"`
		CPU    int    `json:"cpu"`
		Limits struct {
			MaxReplicas int              `json:"maxReplicas"`
			MaxCPU      int              `json:"maxCpu"`
			CPUSizes    map[string][]int `json:"cpuSizes"`
		} `json:"limits"`
	}
	code, body, _ = e.do(as(alice), "GET", "/api/v1/apps/echo", nil)
	_ = json.Unmarshal(body, &app)
	if code != 200 || app.Tier != "standard" || app.Limits.MaxReplicas != 2 || app.Limits.MaxCPU != 1024 || len(app.Limits.CPUSizes["2048"]) != 0 {
		t.Fatalf("app limits: %d %s", code, body)
	}

	// Above the standard ceiling the refusal names the tier that allows more.
	code, body, _ = e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]any{"replicas": 4})
	if code != 400 || !strings.Contains(string(body), "reliable") {
		t.Fatalf("replicas above the standard tier: %d %s", code, body)
	}
	code, body, _ = e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]any{"cpu": 2048, "memoryMb": 4096})
	if code != 400 || !strings.Contains(string(body), "reliable") {
		t.Fatalf("cpu above the standard tier: %d %s", code, body)
	}

	// The same sizing on the reliable tier is accepted, and the app's own
	// limits (its database included) move with it.
	code, body, _ = e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]any{"tier": "reliable", "cpu": 2048, "memoryMb": 4096, "replicas": 4})
	if code != 200 {
		t.Fatalf("reliable sizing: %d %s", code, body)
	}
	var big struct {
		Tier     string `json:"tier"`
		Replicas int    `json:"replicas"`
		Limits   struct {
			MaxReplicas int `json:"maxReplicas"`
		} `json:"limits"`
	}
	_ = json.Unmarshal(body, &big)
	if big.Tier != "reliable" || big.Replicas != 4 || big.Limits.MaxReplicas != 4 {
		t.Fatalf("after the tier change: %s", body)
	}

	// And moving back down while the app is sized above the lower tier is
	// refused, with the same wording.
	code, body, _ = e.do(as(alice), "PATCH", "/api/v1/apps/echo", map[string]any{"tier": "standard"})
	if code != 400 || !strings.Contains(string(body), "standard tier") {
		t.Fatalf("moving down while oversized: %d %s", code, body)
	}
}
