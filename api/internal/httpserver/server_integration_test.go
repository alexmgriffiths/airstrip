package httpserver

// Authorization through the real router against a real Postgres: workspace
// scoping of apps, the member / admin / owner / operator rings, invitation
// create and accept, and the last-owner rule. Skipped unless
// AIRSTRIP_TEST_DATABASE_URL points at a scratch database (it is wiped).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/config"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/egress"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/store"
)

type noGitHub struct{}

func (noGitHub) Configured() bool { return false }
func (noGitHub) GetInstallation(context.Context, int64) (ghapp.Installation, error) {
	return ghapp.Installation{}, errors.New("no github")
}
func (noGitHub) ListReposFor(context.Context, int64) ([]ghapp.Repo, error) { return nil, nil }
func (noGitHub) GetRepo(context.Context, int64, int64) (ghapp.Repo, error) {
	return ghapp.Repo{}, errors.New("no github")
}
func (noGitHub) BranchHead(context.Context, int64, string, string) (ghapp.Head, error) {
	return ghapp.Head{}, errors.New("no github")
}
func (noGitHub) SnapshotFor(context.Context, int64, string, string, string) (fs.FS, error) {
	return nil, errors.New("no github")
}
func (noGitHub) ReadFile(context.Context, int64, string, string, string) ([]byte, error) {
	return nil, errors.New("no github")
}
func (noGitHub) FreshInstallationToken(context.Context, int64) (string, error) {
	return "", errors.New("no github")
}

// fakeGitHubApp answers for the GitHub App without touching GitHub: which
// installations exist and who administers the account each sits on.
type fakeGitHubApp struct {
	configured bool
	installs   map[int64]ghapp.Installation
	// admins holds "installation:login" for the people who administer the
	// account an installation sits on.
	admins map[string]bool
	err    error
}

func (f *fakeGitHubApp) Configured() bool               { return f.configured }
func (f *fakeGitHubApp) AppSlug(context.Context) string { return "airstrip-test" }
func (f *fakeGitHubApp) AppURL(context.Context) string {
	return "https://github.com/apps/airstrip-test"
}
func (f *fakeGitHubApp) ListReposFor(context.Context, int64) ([]ghapp.Repo, error) {
	return nil, nil
}
func (f *fakeGitHubApp) GetInstallation(_ context.Context, id int64) (ghapp.Installation, error) {
	if f.err != nil {
		return ghapp.Installation{}, f.err
	}
	in, ok := f.installs[id]
	if !ok {
		return ghapp.Installation{}, errors.New("no such installation")
	}
	return in, nil
}
func (f *fakeGitHubApp) AdministersAccount(_ context.Context, in ghapp.Installation, login string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.admins[strconv.FormatInt(in.ID, 10)+":"+login], nil
}
func (f *fakeGitHubApp) ConvertManifest(context.Context, string) (ghapp.Conversion, error) {
	return ghapp.Conversion{}, errors.New("no github")
}

// install records an installation the fake knows about, optionally with the
// logins that administer its account.
func (f *fakeGitHubApp) install(id int64, account, accountType string, admins ...string) ghapp.Installation {
	in := ghapp.Installation{ID: id, CreatedAt: time.Unix(1700000000, 0).UTC()}
	in.Account.ID, in.Account.Login, in.Account.Type = id*10, account, accountType
	if f.installs == nil {
		f.installs = map[int64]ghapp.Installation{}
	}
	if f.admins == nil {
		f.admins = map[string]bool{}
	}
	f.installs[id] = in
	for _, a := range admins {
		f.admins[strconv.FormatInt(id, 10)+":"+a] = true
	}
	return in
}

type testEnv struct {
	t        *testing.T
	st       *store.Store
	handler  http.Handler
	sessions *auth.Sessions
}

func newTestEnv(t *testing.T) *testEnv { return newTestEnvWith(t, nil) }

// newTestEnvWith is newTestEnv with a GitHub App client of the test's own,
// for the routes that ask GitHub who administers an account.
func newTestEnvWith(t *testing.T, gh githubApp) *testEnv {
	t.Helper()
	url := os.Getenv("AIRSTRIP_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("AIRSTRIP_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.ResetForTest(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Stage: "local", Local: true, PublicURL: "http://airstrip.test", PlatformName: "airstrip", ProductName: "Airstrip", BaseDomain: "airstrip.test", SessionSecret: "0123456789abcdef0123456789abcdef"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := auth.NewSessions(cfg.SessionSecret, false)
	signIn := auth.NewGitHub("id", "secret", cfg.PublicURL, nil, sessions, st, log)
	dep := deploy.New(cfg, st, noGitHub{}, nil, nil, log)
	if gh == nil {
		c, _ := ghapp.New("", "")
		gh = c
	}
	srv := New(cfg, log, Deps{Store: st, Deploy: dep, Egress: egress.New(cfg, st, nil, log), GitHub: gh, SignIn: signIn, Sessions: sessions})
	return &testEnv{t: t, st: st, handler: srv.Handler(), sessions: sessions}
}

// user signs a GitHub user up with a workspace of their own, like the
// callback does, and returns them acting in it.
func (e *testEnv) user(login string, operator bool) domain.User {
	e.t.Helper()
	ctx := context.Background()
	u, err := e.st.UpsertGitHubUser(ctx, store.GitHubProfile{ID: int64(1000 + len(login)*7 + int(login[0])), Login: login, Email: login + "@example.com", Name: login}, operator)
	if err != nil {
		e.t.Fatal(err)
	}
	ws := domain.Workspace{Slug: domain.WorkspaceSlug(login), Name: login}
	if err := e.st.CreateWorkspace(ctx, &ws, u.ID); err != nil {
		e.t.Fatal(err)
	}
	u.WorkspaceID, u.Role = ws.ID, domain.RoleOwner
	return u
}

func (e *testEnv) app(ws, owner, name string, repo int64) domain.App {
	e.t.Helper()
	a := domain.App{WorkspaceID: ws, Name: name, OwnerID: owner, RepoID: repo, RepoFullName: "acme/" + name, InstallationID: 7, DefaultBranch: "main",
		Builder: domain.BuilderStatic, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	if err := e.st.CreateApp(context.Background(), &a); err != nil {
		e.t.Fatal(err)
	}
	return a
}

// do sends a request as the given session (nil for anonymous).
func (e *testEnv) do(sess *auth.Session, method, path string, body any) (int, []byte, *http.Response) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if sess != nil {
		rec := httptest.NewRecorder()
		e.sessions.Issue(rec, *sess)
		for _, c := range rec.Result().Cookies() {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	out, _ := io.ReadAll(rec.Result().Body)
	return rec.Code, out, rec.Result()
}

func as(u domain.User) *auth.Session { return &auth.Session{UserID: u.ID, WorkspaceID: u.WorkspaceID} }

func TestIntegrationWorkspaceScopingAndRings(t *testing.T) {
	e := newTestEnv(t)
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	op := e.user("op", true)
	echo := e.app(alice.WorkspaceID, alice.ID, "echo", 1)
	e.app(bob.WorkspaceID, bob.ID, "echo", 1) // same name, same repo, another workspace

	// Anonymous is 401; /me carries the workspace and role.
	if code, _, _ := e.do(nil, "GET", "/api/v1/apps", nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	var me struct {
		Login     string `json:"login"`
		Operator  bool   `json:"operator"`
		Workspace struct {
			ID   string `json:"id"`
			Role string `json:"role"`
			Slug string `json:"slug"`
		} `json:"workspace"`
	}
	code, body, _ := e.do(as(alice), "GET", "/api/v1/me", nil)
	_ = json.Unmarshal(body, &me)
	if code != 200 || me.Login != "alice" || me.Operator || me.Workspace.ID != alice.WorkspaceID || me.Workspace.Role != "owner" || me.Workspace.Slug != "alice" {
		t.Fatalf("me: %d %s", code, body)
	}

	// Each member sees only their workspace's apps; the same name elsewhere is not found.
	var apps []struct {
		Name, Slug, URL, WorkspaceID string
	}
	code, body, _ = e.do(as(alice), "GET", "/api/v1/apps", nil)
	_ = json.Unmarshal(body, &apps)
	if code != 200 || len(apps) != 1 || apps[0].Slug != echo.Slug || apps[0].URL != "https://"+echo.Slug+".airstrip.test" || apps[0].WorkspaceID != alice.WorkspaceID {
		t.Fatalf("alice's apps: %d %s", code, body)
	}
	if code, body, _ := e.do(as(bob), "GET", "/api/v1/apps/echo", nil); code != 200 || strings.Contains(string(body), echo.Slug) {
		t.Fatalf("bob's echo is his own: %d %s", code, body)
	}
	carol := e.user("carol", false)
	if code, _, _ := e.do(as(carol), "GET", "/api/v1/apps/echo", nil); code != 404 {
		t.Fatalf("an app in another workspace must be 404, got %d", code)
	}
	// Bob in Alice's workspace as a member: sees the app, cannot touch settings.
	if err := e.st.AddMember(context.Background(), alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}
	if code, body, _ := e.do(bobInAlice, "GET", "/api/v1/apps/echo", nil); code != 200 || !strings.Contains(string(body), echo.Slug) {
		t.Fatalf("member reads the workspace app: %d %s", code, body)
	}
	if code, _, _ := e.do(bobInAlice, "GET", "/api/v1/apps/echo/egress", nil); code != 403 {
		t.Fatalf("egress is admin-only, got %d", code)
	}
	for _, path := range []string{"/api/v1/workspace/audit", "/api/v1/workspace/notifications", "/api/v1/workspace/invites"} {
		if code, _, _ := e.do(bobInAlice, "GET", path, nil); code != 403 {
			t.Fatalf("member on %s: %d", path, code)
		}
		if code, _, _ := e.do(as(alice), "GET", path, nil); code != 200 {
			t.Fatalf("owner on %s: %d", path, code)
		}
	}
	if code, _, _ := e.do(bobInAlice, "GET", "/api/v1/workspace/members", nil); code != 200 {
		t.Fatalf("members list is for every member, got %d", code)
	}
	// A stale cookie pointing at a workspace the user left falls back to one they belong to.
	if code, body, _ := e.do(&auth.Session{UserID: carol.ID, WorkspaceID: alice.WorkspaceID}, "GET", "/api/v1/me", nil); code != 200 || !strings.Contains(string(body), carol.WorkspaceID) {
		t.Fatalf("stale workspace cookie: %d %s", code, body)
	}
	// Operators.
	for _, path := range []string{"/api/v1/operator/users", "/api/v1/operator/workspaces", "/api/v1/operator/audit", "/api/v1/operator/database"} {
		if code, _, _ := e.do(as(alice), "GET", path, nil); code != 403 {
			t.Fatalf("non-operator on %s: %d", path, code)
		}
		if code, _, _ := e.do(as(op), "GET", path, nil); code != 200 {
			t.Fatalf("operator on %s: %d", path, code)
		}
	}
	code, body, _ = e.do(as(op), "GET", "/api/v1/operator/workspaces", nil)
	var wss []struct {
		Slug    string `json:"slug"`
		Members int    `json:"members"`
		Apps    int    `json:"apps"`
	}
	_ = json.Unmarshal(body, &wss)
	found := false
	for _, w := range wss {
		if w.Slug == "alice" && w.Members == 2 && w.Apps == 1 {
			found = true
		}
	}
	if code != 200 || !found {
		t.Fatalf("operator workspaces: %d %s", code, body)
	}
	if code, _, _ := e.do(as(op), "PATCH", "/api/v1/operator/users/"+op.ID, map[string]bool{"operator": false}); code != 400 {
		t.Fatalf("removing your own operator flag: %d", code)
	}
	if code, _, _ := e.do(as(op), "PATCH", "/api/v1/operator/users/"+carol.ID, map[string]bool{"operator": true}); code != 200 {
		t.Fatalf("grant operator: %d", code)
	}
	if code, _, _ := e.do(as(carol), "GET", "/api/v1/operator/users", nil); code != 200 {
		t.Fatalf("carol is an operator now, got %d", code)
	}
	// Operators address databases by slug, across workspaces; no database means 409.
	if code, _, _ := e.do(as(op), "POST", "/api/v1/operator/database/"+echo.Slug+"/lift", nil); code != 409 {
		t.Fatalf("lift without a database: %d", code)
	}
	if code, _, _ := e.do(as(op), "POST", "/api/v1/operator/database/nope/lift", nil); code != 404 {
		t.Fatalf("lift unknown slug: %d", code)
	}
	// Switching workspaces needs membership and re-issues the cookie.
	if code, _, _ := e.do(as(bob), "PUT", "/api/v1/me/workspace", map[string]string{"id": carol.WorkspaceID}); code != 404 {
		t.Fatalf("switch to a workspace you are not in: %d", code)
	}
	code, body, resp := e.do(as(bob), "PUT", "/api/v1/me/workspace", map[string]string{"id": alice.WorkspaceID})
	if code != 200 || !strings.Contains(string(body), `"role":"member"`) || len(resp.Cookies()) == 0 {
		t.Fatalf("switch: %d %s cookies=%d", code, body, len(resp.Cookies()))
	}
	// A user with no workspace at all can read /me and create one, but not use app routes.
	if _, err := e.st.UpsertGitHubUser(context.Background(), store.GitHubProfile{ID: 424242, Login: "lonely", Email: "lonely@example.com"}, false); err != nil {
		t.Fatal(err)
	}
	var lonely domain.User
	for _, u := range must(e.st.ListUsers(context.Background())) {
		if u.Login == "lonely" {
			lonely = u
		}
	}
	if code, _, _ := e.do(as(lonely), "GET", "/api/v1/apps", nil); code != 403 {
		t.Fatalf("no workspace: %d", code)
	}
	code, body, _ = e.do(as(lonely), "POST", "/api/v1/workspaces", map[string]string{"name": "Lonely Co"})
	if code != 201 || !strings.Contains(string(body), `"slug":"lonely-co"`) || !strings.Contains(string(body), `"role":"owner"`) {
		t.Fatalf("create workspace: %d %s", code, body)
	}
}

func TestIntegrationInvitesAndOwners(t *testing.T) {
	e := newTestEnv(t)
	alice := e.user("alice", false)
	bob := e.user("bob", false)
	carol := e.user("carol", false)

	// Only admins invite; a member gets 403. Bad input is 400.
	if code, _, _ := e.do(as(bob), "POST", "/api/v1/workspace/invites", map[string]string{"email": "x@example.com"}); code != 201 {
		t.Fatalf("owner of own workspace invites: %d", code)
	}
	if code, _, _ := e.do(as(alice), "POST", "/api/v1/workspace/invites", map[string]string{"email": "nope", "role": "admin"}); code != 400 {
		t.Fatalf("bad email: %d", code)
	}
	if code, _, _ := e.do(as(alice), "POST", "/api/v1/workspace/invites", map[string]string{"email": "bob@example.com", "role": "king"}); code != 400 {
		t.Fatalf("bad role: %d", code)
	}
	code, body, _ := e.do(as(alice), "POST", "/api/v1/workspace/invites", map[string]string{"email": "Bob@Example.com", "role": "admin"})
	var inv struct {
		ID, Email, Role, URL string
	}
	_ = json.Unmarshal(body, &inv)
	if code != 201 || inv.Email != "bob@example.com" || inv.Role != "admin" || !strings.HasPrefix(inv.URL, "http://airstrip.test/invite/") {
		t.Fatalf("create invite: %d %s", code, body)
	}
	token := strings.TrimPrefix(inv.URL, "http://airstrip.test/invite/")
	// The list never carries the token.
	if code, body, _ := e.do(as(alice), "GET", "/api/v1/workspace/invites", nil); code != 200 || strings.Contains(string(body), token) || !strings.Contains(string(body), inv.ID) {
		t.Fatalf("list invites: %d %s", code, body)
	}
	// Anyone with the link can see what it is for.
	if code, body, _ := e.do(nil, "GET", "/api/v1/invites/"+token, nil); code != 200 || !strings.Contains(string(body), `"slug":"alice"`) || !strings.Contains(string(body), `"email":"bob@example.com"`) {
		t.Fatalf("peek invite: %d %s", code, body)
	}
	if code, _, _ := e.do(nil, "GET", "/api/v1/invites/not-a-token", nil); code != 404 {
		t.Fatalf("unknown token: %d", code)
	}
	// The wrong person cannot accept it; the right one can, once.
	if code, _, _ := e.do(as(carol), "POST", "/api/v1/invites/"+token+"/accept", nil); code != 403 {
		t.Fatalf("carol accepting bob's invite: %d", code)
	}
	code, body, resp := e.do(as(bob), "POST", "/api/v1/invites/"+token+"/accept", nil)
	if code != 200 || !strings.Contains(string(body), `"role":"admin"`) || !strings.Contains(string(body), alice.WorkspaceID) || len(resp.Cookies()) == 0 {
		t.Fatalf("accept: %d %s", code, body)
	}
	if code, _, _ := e.do(as(bob), "POST", "/api/v1/invites/"+token+"/accept", nil); code != 410 {
		t.Fatalf("second accept: %d", code)
	}
	if code, _, _ := e.do(nil, "GET", "/api/v1/invites/"+token, nil); code != 410 {
		t.Fatalf("peek after accept: %d", code)
	}
	// Bob is now an admin of Alice's workspace: settings open, but not ownership.
	bobInAlice := &auth.Session{UserID: bob.ID, WorkspaceID: alice.WorkspaceID}
	if code, _, _ := e.do(bobInAlice, "GET", "/api/v1/workspace/notifications", nil); code != 200 {
		t.Fatalf("admin reads workspace settings: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "PATCH", "/api/v1/workspace", map[string]string{"name": "Alice & Co"}); code != 200 {
		t.Fatalf("admin renames: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "POST", "/api/v1/workspace/invites", map[string]string{"email": "c@example.com", "role": "owner"}); code != 403 {
		t.Fatalf("admin inviting an owner: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "PATCH", "/api/v1/workspace/members/"+bob.ID, map[string]string{"role": "owner"}); code != 403 {
		t.Fatalf("admin promoting themselves: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "DELETE", "/api/v1/workspace/members/"+alice.ID, nil); code != 403 {
		t.Fatalf("admin removing the owner: %d", code)
	}
	// The last owner cannot demote themselves: somebody has to own it.
	if code, _, _ := e.do(as(alice), "PATCH", "/api/v1/workspace/members/"+alice.ID, map[string]string{"role": "member"}); code != 409 {
		t.Fatalf("demoting the last owner: %d", code)
	}
	// They may leave, though: the longest-standing admin takes the
	// workspace over rather than it being left without an owner.
	if code, _, _ := e.do(as(alice), "DELETE", "/api/v1/workspace/members/"+alice.ID, nil); code != 204 {
		t.Fatalf("last owner leaving: %d", code)
	}
	if m, err := e.st.GetMembership(context.Background(), alice.WorkspaceID, bob.ID); err != nil || m.Role != domain.RoleOwner {
		t.Fatalf("bob should have been promoted to owner: %+v %v", m, err)
	}
	if code, body, _ := e.do(bobInAlice, "GET", "/api/v1/workspace/members", nil); code != 200 || strings.Contains(string(body), alice.ID) {
		t.Fatalf("members after alice left: %d %s", code, body)
	}
	// A member can leave on their own; revoking an invite is 204 then 404.
	if err := e.st.AddMember(context.Background(), alice.WorkspaceID, carol.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.do(&auth.Session{UserID: carol.ID, WorkspaceID: alice.WorkspaceID}, "DELETE", "/api/v1/workspace/members/"+carol.ID, nil); code != 204 {
		t.Fatalf("member leaving: %d", code)
	}
	code, body, _ = e.do(bobInAlice, "POST", "/api/v1/workspace/invites", map[string]string{"email": "d@example.com"})
	var second struct{ ID string }
	_ = json.Unmarshal(body, &second)
	if code != 201 || second.ID == "" {
		t.Fatalf("second invite: %d %s", code, body)
	}
	if code, _, _ := e.do(bobInAlice, "DELETE", "/api/v1/workspace/invites/"+second.ID, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if code, _, _ := e.do(bobInAlice, "DELETE", "/api/v1/workspace/invites/"+second.ID, nil); code != 404 {
		t.Fatalf("revoke again: %d", code)
	}
	// Every one of those actions landed in the workspace's audit trail.
	code, body, _ = e.do(bobInAlice, "GET", "/api/v1/workspace/audit", nil)
	for _, action := range []string{"invite.create", "invite.accept", "workspace.rename", "workspace.owner_promoted", "member.leave", "invite.revoke"} {
		if !strings.Contains(string(body), `"action":"`+action+`"`) {
			t.Fatalf("audit missing %s: %d %s", action, code, body)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// The per-workspace scan policy over the API: what PATCH accepts, who may
// send it, and what it audits.
func TestIntegrationScanPolicyPatch(t *testing.T) {
	e := newTestEnv(t)
	owner := e.user("polly", false)
	member := e.user("mo", false)
	if err := e.st.AddMember(context.Background(), owner.WorkspaceID, member.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	member.WorkspaceID, member.Role = owner.WorkspaceID, domain.RoleMember

	// The defaults are on the workspace from the start.
	code, body, _ := e.do(as(owner), "GET", "/api/v1/me", nil)
	if code != 200 || !strings.Contains(string(body), `"scanVulnerabilities":"warn"`) || !strings.Contains(string(body), `"scanSecrets":"block"`) {
		t.Fatalf("me: %d %s", code, body)
	}

	for _, bad := range []map[string]any{
		{"scanVulnerabilities": "off"},
		{"scanSecrets": ""},
		{"scanVulnerabilities": "warn", "scanSecrets": "BLOCK"},
	} {
		if code, body, _ := e.do(as(owner), "PATCH", "/api/v1/workspace", bad); code != 400 {
			t.Fatalf("%v should be rejected: %d %s", bad, code, body)
		}
	}
	// A member may not change it.
	if code, _, _ := e.do(as(member), "PATCH", "/api/v1/workspace", map[string]any{"scanSecrets": "warn"}); code != 403 {
		t.Fatalf("member patch: %d", code)
	}
	// One class at a time; the other keeps its value.
	code, body, _ = e.do(as(owner), "PATCH", "/api/v1/workspace", map[string]any{"scanVulnerabilities": "block"})
	if code != 200 || !strings.Contains(string(body), `"scanVulnerabilities":"block"`) || !strings.Contains(string(body), `"scanSecrets":"block"`) {
		t.Fatalf("patch vulnerabilities: %d %s", code, body)
	}
	code, body, _ = e.do(as(owner), "PATCH", "/api/v1/workspace", map[string]any{"scanSecrets": "warn", "name": "Polly Co"})
	if code != 200 || !strings.Contains(string(body), `"scanSecrets":"warn"`) || !strings.Contains(string(body), `"name":"Polly Co"`) {
		t.Fatalf("patch secrets and name: %d %s", code, body)
	}
	evs, err := e.st.ListAudit(context.Background(), owner.WorkspaceID, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var policy, rename int
	for _, ev := range evs {
		switch ev.Action {
		case "workspace.scan_policy":
			policy++
		case "workspace.rename":
			rename++
		}
	}
	if policy != 2 || rename != 1 {
		t.Fatalf("audit: %d policy, %d rename in %+v", policy, rename, evs)
	}
}

// The override endpoint: only workspace admins, and only on a deployment
// the security scan actually stopped.
func TestIntegrationScanOverrideAuthorization(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.user("olive", false)
	member := e.user("mel", false)
	if err := e.st.AddMember(ctx, owner.WorkspaceID, member.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	member.WorkspaceID, member.Role = owner.WorkspaceID, domain.RoleMember
	app := e.app(owner.WorkspaceID, owner.ID, "gated", 31)

	clean := domain.Deployment{AppID: app.ID, CommitSHA: "abc", Trigger: domain.TriggerPush, TriggeredBy: "github", BuildStatus: domain.PhasePending, RolloutStatus: domain.PhasePending}
	if err := e.st.CreateDeployment(ctx, &clean); err != nil {
		t.Fatal(err)
	}
	// Nothing blocked: there is nothing to override.
	code, body, _ := e.do(as(owner), "POST", "/api/v1/apps/gated/deployments/1/override", nil)
	if code != 409 || !strings.Contains(string(body), "nothing to override") {
		t.Fatalf("clean deployment: %d %s", code, body)
	}
	// A deployment the scan stopped.
	no := false
	clean.BuildStatus, clean.RolloutStatus, clean.ScanPassed, clean.ScanBlocked = domain.PhaseFailed, domain.PhaseSkipped, &no, domain.ScanSecrets
	clean.ScanFindings = []domain.ScanFinding{{Kind: "secret", ID: "aws-access-key-id", Path: "workspace/.env", Class: "secret", Severity: "CRITICAL", Line: 3}}
	if err := e.st.UpdateDeployment(ctx, clean); err != nil {
		t.Fatal(err)
	}
	// The UI learns which class to offer the override for.
	code, body, _ = e.do(as(member), "GET", "/api/v1/apps/gated/deployments/1", nil)
	if code != 200 || !strings.Contains(string(body), `"scanBlocked":"secrets"`) {
		t.Fatalf("deployment json: %d %s", code, body)
	}
	// A member may not deploy it anyway.
	if code, _, _ := e.do(as(member), "POST", "/api/v1/apps/gated/deployments/1/override", nil); code != 403 {
		t.Fatalf("member override: %d", code)
	}
	// An admin gets past the checks; this control plane has no AWS, so the
	// deployment itself cannot be queued here (the deploy tests cover that).
	code, body, _ = e.do(as(owner), "POST", "/api/v1/apps/gated/deployments/1/override", nil)
	if code != 503 {
		t.Fatalf("admin override without AWS: %d %s", code, body)
	}
	if code, _, _ := e.do(as(owner), "POST", "/api/v1/apps/gated/deployments/9/override", nil); code != 404 {
		t.Fatalf("unknown deployment: %d", code)
	}
}
