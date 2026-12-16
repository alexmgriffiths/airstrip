package store

import (
	"airstrip/api/internal/domain"
	"context"
	"testing"
	"time"
)

func TestIntegrationUsageOwnershipAndOrphanEvidenceSurviveDeletion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "inventory", false)
	app := domain.App{WorkspaceID: u.WorkspaceID, OwnerID: u.ID, Name: "inventory", RepoID: 23, RepoFullName: "org/app", InstallationID: 1, DefaultBranch: "main", Builder: domain.BuilderBuildpacks, Port: 3000, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	if err := s.CreateApp(ctx, &app); err != nil {
		t.Fatal(err)
	}
	from := time.Now().Add(-time.Hour)
	if _, err := s.pool.Exec(ctx, `INSERT INTO app_domains(app_id,domain,status,created_at) VALUES($1,'customer.example','active',$2)`, app.ID, from); err != nil {
		t.Fatal(err)
	}
	app.ResourceGeneration = "generation"
	app.Runtime = domain.RuntimeServerless
	app.HasStorage = true
	d := domain.Deployment{AppID: app.ID, CommitSHA: "sha", Trigger: domain.TriggerManual, BuildID: "build-123", BuildStatus: domain.PhaseSucceeded, RolloutStatus: domain.PhaseSucceeded, Execution: domain.Execution{RolloutApp: &app}}
	if err := s.CreateDeployment(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscoverResource(ctx, "us-east-1", "airstrip-app-known", map[string]string{"app": app.Slug, "app-id": app.ID, "resource-kind": "root"}); err != nil {
		t.Fatal(err)
	}
	claims, _ := s.ResourceClaims(ctx, app.ID)
	if len(claims) != 0 {
		t.Fatal("a live owner's untracked stack was selected for deletion")
	}
	if err := s.DeleteApp(ctx, app.ID); err != nil {
		t.Fatal(err)
	}
	inventory, err := s.UsageInventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].ResourceGeneration != "generation" || !inventory[0].HasStorage {
		t.Fatalf("lost resource ownership: %+v %v", inventory, err)
	}
	builds, err := s.UnmeteredInventoryBuilds(ctx)
	if err != nil || len(builds) != 1 || builds[0].WorkspaceID != u.WorkspaceID {
		t.Fatalf("lost build ownership: %+v %v", builds, err)
	}
	hosts, err := s.UsageHostnames(ctx, app.ID, from, time.Now().Add(time.Hour))
	if err != nil || len(hosts) != 1 || hosts[0].To.After(time.Now()) {
		t.Fatalf("deleted hostname remained owned: %+v %v", hosts, err)
	}
	if err := s.DiscoverResource(ctx, "us-east-1", "airstrip-app-known", map[string]string{"app": app.Slug, "app-id": app.ID, "resource-kind": "root"}); err != nil {
		t.Fatal(err)
	}
	claims, _ = s.ResourceClaims(ctx, app.ID)
	if len(claims) != 1 || claims[0].State != "deleting" {
		t.Fatalf("proven orphan was not adopted: %+v", claims)
	}
	if err := s.DiscoverResource(ctx, "us-east-1", "airstrip-app-unknown", map[string]string{"app": "unknown", "resource-kind": "root"}); err != nil {
		t.Fatal(err)
	}
	var disposition string
	if err := s.pool.QueryRow(ctx, `SELECT disposition FROM resource_discoveries WHERE name='airstrip-app-unknown'`).Scan(&disposition); err != nil || disposition != "quarantined" {
		t.Fatal("unknown resources must not be deleted on missing rows alone")
	}
}
