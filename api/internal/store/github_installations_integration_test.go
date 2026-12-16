package store

import (
	"context"
	"errors"
	"testing"

	"airstrip/api/internal/domain"
)

// The installation registry: upserts that never undo an attachment, the
// per-workspace and operator listings, push routing by installation, the
// detach guard's query, deletion, and boot-time adoption.
func TestIntegrationGitHubInstallations(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	alice := signIn(t, s, "alice", false)
	bob := signIn(t, s, "bob", false)

	// The webhook sees the installation first: a bare, unattached row.
	if err := s.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 42, AccountLogin: "acme", AccountType: "Organization", AccountID: 9}); err != nil {
		t.Fatal(err)
	}
	// Then the setup redirect attaches it with nothing but the id.
	if err := s.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 42, WorkspaceID: alice.WorkspaceID}); err != nil {
		t.Fatal(err)
	}
	in, err := s.GetInstallation(ctx, 42)
	if err != nil || in.WorkspaceID != alice.WorkspaceID || in.AccountLogin != "acme" || in.AccountID != 9 || in.InstalledAt.IsZero() {
		t.Fatalf("attach must keep the account details: %+v %v", in, err)
	}
	// A later webhook without a workspace must not detach it.
	if err := s.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 42, AccountLogin: "acme", AccountType: "Organization", AccountID: 9}); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.GetInstallation(ctx, 42); in.WorkspaceID != alice.WorkspaceID {
		t.Fatalf("webhook upsert detached the installation: %+v", in)
	}
	// Bob's own installation, and one nobody has claimed.
	if err := s.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 43, WorkspaceID: bob.WorkspaceID, AccountLogin: "bob", AccountType: "User"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 44, AccountLogin: "orphan", AccountType: "Bot"}); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.GetInstallation(ctx, 44); in.AccountType != "Organization" {
		t.Fatalf("unknown account types normalize to Organization: %+v", in)
	}

	mine, err := s.ListWorkspaceInstallations(ctx, alice.WorkspaceID)
	if err != nil || len(mine) != 1 || mine[0].ID != 42 {
		t.Fatalf("alice's installations: %+v %v", mine, err)
	}
	all, err := s.ListInstallations(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("every installation: %+v %v", all, err)
	}
	for _, row := range all {
		switch row.ID {
		case 42:
			if row.WorkspaceName != "alice" {
				t.Fatalf("operator view carries the workspace name: %+v", row)
			}
		case 44:
			if row.WorkspaceID != "" || row.WorkspaceName != "" {
				t.Fatalf("orphan row: %+v", row)
			}
		}
	}

	// Apps: alice's app on 42, bob's app on the same repo through 43, and
	// an older app of alice's that does not know its installation.
	mk := func(ws, owner, name string, repo, inst int64) domain.App {
		a := domain.App{WorkspaceID: ws, Name: name, OwnerID: owner, RepoID: repo, RepoFullName: "acme/" + name, InstallationID: inst, DefaultBranch: "main",
			Builder: domain.BuilderStatic, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
		if err := s.CreateApp(ctx, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	ours := mk(alice.WorkspaceID, alice.ID, "echo", 1, 42)
	theirs := mk(bob.WorkspaceID, bob.ID, "echo", 1, 43)
	legacy := mk(alice.WorkspaceID, alice.ID, "old", 2, 0)
	if got, _ := s.GetAppByID(ctx, legacy.ID); got.InstallationID != 0 {
		t.Fatalf("NULL installation reads back as 0, got %d", got.InstallationID)
	}

	// A push from 42 reaches alice's app only; from 43, bob's only.
	apps, err := s.ListAppsForPush(ctx, 1, 42)
	if err != nil || len(apps) != 1 || apps[0].ID != ours.ID {
		t.Fatalf("push from 42: %+v %v", apps, err)
	}
	apps, _ = s.ListAppsForPush(ctx, 1, 43)
	if len(apps) != 1 || apps[0].ID != theirs.ID {
		t.Fatalf("push from 43: %+v", apps)
	}
	// An app without an installation is reached through its workspace's.
	apps, _ = s.ListAppsForPush(ctx, 2, 42)
	if len(apps) != 1 || apps[0].ID != legacy.ID {
		t.Fatalf("legacy app via workspace: %+v", apps)
	}
	if apps, _ := s.ListAppsForPush(ctx, 2, 43); len(apps) != 0 {
		t.Fatalf("legacy app must not be reached from another workspace's installation: %+v", apps)
	}

	// Adoption fills the legacy app in; bob's workspace has one too, but
	// its app already knows.
	if n, err := s.AdoptInstallations(ctx); err != nil || n != 1 {
		t.Fatalf("adopt: n=%d err=%v", n, err)
	}
	if got, _ := s.GetAppByID(ctx, legacy.ID); got.InstallationID != 42 {
		t.Fatalf("legacy app should have adopted 42, got %d", got.InstallationID)
	}
	if err := s.SetAppInstallation(ctx, legacy.ID, 0); err != nil {
		t.Fatal(err)
	}
	// With two installations in the workspace, adoption does not guess.
	if err := s.UpsertInstallation(ctx, domain.GitHubInstallation{ID: 45, WorkspaceID: alice.WorkspaceID, AccountLogin: "acme-2"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.AdoptInstallations(ctx); n != 0 {
		t.Fatalf("ambiguous adoption must not happen, adopted %d", n)
	}

	// The detach guard: which apps use an installation, per workspace.
	using, err := s.ListAppsUsingInstallation(ctx, alice.WorkspaceID, 42)
	if err != nil || len(using) != 1 || using[0].Name != "echo" {
		t.Fatalf("apps using 42 in alice's workspace: %+v %v", using, err)
	}
	if using, _ := s.ListAppsUsingInstallation(ctx, bob.WorkspaceID, 42); len(using) != 0 {
		t.Fatalf("bob's workspace has nothing on 42: %+v", using)
	}

	// Suspend, attach and detach, unknown ids.
	if err := s.SetInstallationSuspended(ctx, 42, true); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.GetInstallation(ctx, 42); !in.Suspended {
		t.Fatal("suspended flag not set")
	}
	if err := s.SetInstallationWorkspace(ctx, 44, bob.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if mine, _ := s.ListWorkspaceInstallations(ctx, bob.WorkspaceID); len(mine) != 2 {
		t.Fatalf("bob should have two installations: %+v", mine)
	}
	if err := s.SetInstallationWorkspace(ctx, 44, ""); err != nil {
		t.Fatal(err)
	}
	if in, _ := s.GetInstallation(ctx, 44); in.WorkspaceID != "" {
		t.Fatalf("detach: %+v", in)
	}
	if err := s.SetInstallationWorkspace(ctx, 999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown installation: %v", err)
	}
	if _, err := s.GetInstallation(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown installation get: %v", err)
	}

	// Uninstalling drops the row and the apps forget it.
	if err := s.DeleteInstallation(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetInstallation(ctx, 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted installation still there: %v", err)
	}
	if got, _ := s.GetAppByID(ctx, ours.ID); got.InstallationID != 0 {
		t.Fatalf("app should forget a deleted installation, got %d", got.InstallationID)
	}
	// Deleting the workspace leaves the row unattached rather than failing.
	if _, err := s.pool.Exec(ctx, `DELETE FROM apps WHERE workspace_id = $1`, bob.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM workspaces WHERE id = $1`, bob.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if in, err := s.GetInstallation(ctx, 43); err != nil || in.WorkspaceID != "" {
		t.Fatalf("workspace deletion should detach: %+v %v", in, err)
	}
}

// The migration turns the single installation every app used into a row,
// attached when only one workspace used it.
func TestIntegrationInstallationBackfill(t *testing.T) {
	s := openBareStore(t)
	ctx := context.Background()
	if err := s.migrateUpTo(ctx, "0015_workspaces.sql"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, name, login) VALUES ('u1', 'a@example.com', 'A', 'a'), ('u2', 'b@example.com', 'B', 'b')`,
		`INSERT INTO workspaces (id, slug, name) VALUES ('w1', 'one', 'One'), ('w2', 'two', 'Two')`,
		`INSERT INTO apps (id, workspace_id, name, slug, owner_id, repo_id, repo_full_name, installation_id, builder, rule_priority) VALUES ('a1', 'w1', 'echo', 'echo-aaaa', 'u1', 1, 'acme/echo', 7, 'static', 100)`,
		`INSERT INTO apps (id, workspace_id, name, slug, owner_id, repo_id, repo_full_name, installation_id, builder, rule_priority) VALUES ('a2', 'w2', 'echo', 'echo-bbbb', 'u2', 1, 'acme/echo', 7, 'static', 101)`,
		`INSERT INTO apps (id, workspace_id, name, slug, owner_id, repo_id, repo_full_name, installation_id, builder, rule_priority) VALUES ('a3', 'w1', 'solo', 'solo-cccc', 'u1', 2, 'acme/solo', 8, 'static', 102)`,
	} {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	shared, err := s.GetInstallation(ctx, 7)
	if err != nil || shared.WorkspaceID != "" {
		t.Fatalf("an installation two workspaces used stays unattached: %+v %v", shared, err)
	}
	solo, err := s.GetInstallation(ctx, 8)
	if err != nil || solo.WorkspaceID != "w1" {
		t.Fatalf("an installation one workspace used is attached to it: %+v %v", solo, err)
	}
	if a, _ := s.GetAppByID(ctx, "a1"); a.InstallationID != 7 {
		t.Fatalf("apps keep their installation id: %+v", a)
	}
}
