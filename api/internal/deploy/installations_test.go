package deploy

// Push routing by installation, and the boot-time adoption of a workspace's
// only installation. The fake store's installation methods live here too.

import (
	"context"
	"testing"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/store"
)

// --- fake store: installations ----------------------------------------------

func (f *fakeStore) ListWorkspaceInstallations(_ context.Context, workspaceID string) ([]domain.GitHubInstallation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.GitHubInstallation
	for _, in := range f.installs {
		if in.WorkspaceID == workspaceID {
			out = append(out, in)
		}
	}
	return out, nil
}

func (f *fakeStore) ListInstallations(context.Context) ([]store.InstallationSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.InstallationSummary, 0, len(f.installs))
	for _, in := range f.installs {
		out = append(out, store.InstallationSummary{GitHubInstallation: in})
	}
	return out, nil
}

func (f *fakeStore) UpsertInstallation(_ context.Context, in domain.GitHubInstallation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, cur := range f.installs {
		if cur.ID == in.ID {
			if in.WorkspaceID == "" {
				in.WorkspaceID = cur.WorkspaceID
			}
			if in.AccountLogin == "" {
				in.AccountLogin, in.AccountType = cur.AccountLogin, cur.AccountType
			}
			f.installs[i] = in
			return nil
		}
	}
	f.installs = append(f.installs, in)
	return nil
}

// ListAppsForPush mirrors the SQL: the repo's apps on that installation,
// plus those with no installation in a workspace the installation is attached to.
func (f *fakeStore) ListAppsForPush(_ context.Context, repoID, installationID int64) ([]domain.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	attached := map[string]bool{}
	for _, in := range f.installs {
		if in.ID == installationID && in.WorkspaceID != "" {
			attached[in.WorkspaceID] = true
		}
	}
	var out []domain.App
	for _, a := range f.apps {
		if a.RepoID != repoID {
			continue
		}
		if a.InstallationID == installationID || (a.InstallationID == 0 && attached[a.WorkspaceID]) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) SetAppInstallation(_ context.Context, appID string, installationID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[appID]
	a.InstallationID = installationID
	f.apps[appID] = a
	return nil
}

func (f *fakeStore) AdoptInstallations(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	perWorkspace := map[string][]int64{}
	for _, in := range f.installs {
		if in.WorkspaceID != "" {
			perWorkspace[in.WorkspaceID] = append(perWorkspace[in.WorkspaceID], in.ID)
		}
	}
	n := 0
	for id, a := range f.apps {
		if a.InstallationID == 0 && len(perWorkspace[a.WorkspaceID]) == 1 {
			a.InstallationID = perWorkspace[a.WorkspaceID][0]
			f.apps[id] = a
			n++
		}
	}
	return n, nil
}

// --- tests -------------------------------------------------------------------

// readyApp puts an idle app straight into the fake store.
func readyApp(h *harness, id, ws string, installation int64) domain.App {
	a := domain.App{ID: id, WorkspaceID: ws, Name: "demo", Slug: "demo-" + id, OwnerID: "u1", RepoID: 7, RepoFullName: "acme/demo",
		InstallationID: installation, DefaultBranch: "main", Builder: domain.BuilderStatic, Status: domain.AppStatusActive, Kind: domain.AppKindWeb}
	h.store.mu.Lock()
	h.store.apps[id] = a
	h.store.mu.Unlock()
	return a
}

// A push names the installation it came through; only the workspace that
// installation is attached to deploys, even when another workspace is
// backed by the same repository through its own installation.
func TestPushRoutesByInstallation(t *testing.T) {
	h := newHarness(t)
	h.store.installs = []domain.GitHubInstallation{
		{ID: 42, WorkspaceID: workspace, AccountLogin: "acme"},
		{ID: 43, WorkspaceID: "ws2", AccountLogin: "acme-fork"},
	}
	ours := readyApp(h, "a1", workspace, 42)
	theirs := readyApp(h, "a2", "ws2", 43)
	unknown := readyApp(h, "a3", workspace, 0) // created before it learned its installation

	ev := pushEvent("bbb", "ship")
	ev.Installation.ID = 42
	h.svc.HandlePush(ev)

	if d := h.latest(t, ours.ID); d.Number != 1 || d.CommitSHA != "bbb" {
		t.Fatalf("our app should deploy from installation 42: %+v", d)
	}
	if d := h.latest(t, theirs.ID); d.Number != 0 {
		t.Fatalf("the other workspace's app must not deploy from installation 42: %+v", d)
	}
	if d := h.latest(t, unknown.ID); d.Number != 1 {
		t.Fatalf("an app without an installation in the attached workspace deploys: %+v", d)
	}
	h.store.mu.Lock()
	learned := h.store.apps[unknown.ID].InstallationID
	h.store.mu.Unlock()
	if learned != 42 {
		t.Fatalf("the push should have taught the app its installation, got %d", learned)
	}

	ev.Installation.ID = 43
	ev.After = "ccc"
	h.svc.HandlePush(ev)
	if d := h.latest(t, theirs.ID); d.Number != 1 || d.CommitSHA != "ccc" {
		t.Fatalf("the other workspace deploys from its own installation: %+v", d)
	}
	if d := h.latest(t, ours.ID); d.CommitSHA != "bbb" {
		t.Fatalf("installation 43 must not reach our app: %+v", d)
	}
}

// Apps created before per-workspace installations adopt their workspace's
// only installation at boot; bare installation rows get their account
// details from GitHub.
func TestSyncInstallationsAdoptsAndRefreshes(t *testing.T) {
	h := newHarness(t)
	h.store.installs = []domain.GitHubInstallation{
		{ID: 42, WorkspaceID: workspace},                                                                         // bare row from the migration
		{ID: 50, WorkspaceID: "ws2", AccountLogin: "two-a"}, {ID: 51, WorkspaceID: "ws2", AccountLogin: "two-b"}, // ambiguous
	}
	legacy := readyApp(h, "a1", workspace, 0)
	ambiguous := readyApp(h, "a2", "ws2", 0)

	h.svc.SyncInstallations(context.Background())

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if got := h.store.apps[legacy.ID].InstallationID; got != 42 {
		t.Fatalf("legacy app should adopt the workspace's only installation, got %d", got)
	}
	if got := h.store.apps[ambiguous.ID].InstallationID; got != 0 {
		t.Fatalf("an app in a workspace with two installations must not guess, got %d", got)
	}
	if in := h.store.installs[0]; in.AccountLogin != "acme" || in.AccountType != "Organization" || in.WorkspaceID != workspace {
		t.Fatalf("bare row should be refreshed from GitHub and keep its workspace: %+v", in)
	}
}

// CreateApp records the installation the repository was found through.
func TestCreateAppRecordsInstallation(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	if app.InstallationID != 42 {
		t.Fatalf("installation id = %d, want 42", app.InstallationID)
	}
	h.store.installs = nil
	if _, err := h.svc.CreateApp(context.Background(), actor, CreateAppInput{Name: "other", RepoID: 7, Builder: domain.BuilderStatic}); err != ErrNoInstallation {
		t.Fatalf("without an installation CreateApp should fail with ErrNoInstallation, got %v", err)
	}
	var _ ghapp.Installation // the fake's GetInstallation returns one
}
