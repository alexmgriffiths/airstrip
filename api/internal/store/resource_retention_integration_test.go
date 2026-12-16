package store

import (
	"airstrip/api/internal/domain"
	"context"
	"strings"
	"testing"
	"time"
)

func TestIntegrationResourceRetentionBeyondListingWindow(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "retention", false)
	a := domain.App{WorkspaceID: u.WorkspaceID, OwnerID: u.ID, Name: "retention", RepoID: 7, RepoFullName: "org/retention", InstallationID: 1, DefaultBranch: "main", Builder: domain.BuilderBuildpacks, Port: 3000, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	if err := s.CreateApp(ctx, &a); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-60 * 24 * time.Hour)
	for n := 0; n < 215; n++ {
		d := domain.Deployment{AppID: a.ID, CommitSHA: "sha", Trigger: domain.TriggerManual, BuildStatus: domain.PhaseSucceeded, RolloutStatus: domain.PhaseSucceeded, Artifact: a.Slug + "/" + NewID()}
		if err := s.CreateDeployment(ctx, &d); err != nil {
			t.Fatal(err)
		}
		d.FinishedAt = &old
		d.Superseded = n < 214
		if err := s.UpdateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE deployments SET started_at=$1 WHERE app_id=$2`, old, a.ID); err != nil {
		t.Fatal(err)
	}
	first, err := s.PrunableDeployments(ctx, time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 100 || first[0].Number != 1 {
		t.Fatalf("retention ignores old records: %d %+v", len(first), first)
	}
	for _, d := range first {
		now := time.Now()
		d.ResourcesPrunedAt = &now
		if err := s.UpdateDeployment(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	rest, err := s.PrunableDeployments(ctx, time.Now().Add(-30*24*time.Hour))
	if err != nil || len(rest) != 100 {
		t.Fatalf("janitor does not continue across batches: %d %v", len(rest), err)
	}
	if err := s.ReserveRoutingKeys(ctx, a.ID, "old", map[string]string{"f:old/a": "1"}, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE edge_route_keys SET last_seen=$1`, old); err != nil {
		t.Fatal(err)
	}
	expired, err := s.ExpiredRoutingKeys(ctx, time.Now().Add(-30*24*time.Hour))
	if err != nil || len(expired) != 1 {
		t.Fatalf("expiry: %v %v", expired, err)
	}
	if err := s.ReserveRoutingKeys(ctx, a.ID, "new", map[string]string{"f:old/a": "1"}, nil, 0); err != nil {
		t.Fatal(err)
	}
	expired, _ = s.ExpiredRoutingKeys(ctx, time.Now().Add(-30*24*time.Hour))
	if len(expired) != 0 {
		t.Fatal("adopted route expired")
	}
	if err := s.ReserveRoutingKeys(ctx, a.ID, "too-big", map[string]string{strings.Repeat("x", 513): "1"}, nil, 0); err == nil {
		t.Fatal("oversize key accepted")
	}
	if err := s.ReserveRoutingKeys(ctx, a.ID, "full", map[string]string{"f:new": "1"}, nil, 4<<20); err == nil {
		t.Fatal("provider capacity was ignored")
	}
}
