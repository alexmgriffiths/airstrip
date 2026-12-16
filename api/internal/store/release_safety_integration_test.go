package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"airstrip/api/internal/domain"
)

func TestIntegrationReleaseSafety(t *testing.T) {
	s := openBareStore(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Migrate(ctx); err != nil {
				t.Errorf("concurrent migration: %v", err)
			}
		}()
	}
	wg.Wait()
	u := signIn(t, s, "release", false)
	a := domain.App{WorkspaceID: u.WorkspaceID, OwnerID: u.ID, Name: "release-test", RepoID: 27, RepoFullName: "org/release-test", InstallationID: 1, DefaultBranch: "main", Builder: domain.BuilderBuildpacks, Port: 3000, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	if err := s.CreateApp(ctx, &a); err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := domain.Deployment{AppID: a.ID, CommitSHA: "abc", Trigger: domain.TriggerManual, BuildStatus: domain.PhasePending, RolloutStatus: domain.PhasePending, Execution: domain.Execution{BuildKey: "abc-config", TaskDefinition: "task:new", PreviousTaskDefinition: "task:old"}}
			err := s.CreateDeployment(ctx, &d)
			if err == nil {
				accepted.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Errorf("admission: %v", err)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("admitted %d deployments", accepted.Load())
	}
	ds, err := s.ListDeployments(ctx, a.ID, 1)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deployments: %v %v", ds, err)
	}
	if ds[0].BuildKey != "abc-config" || ds[0].TaskDefinition != "task:new" {
		t.Fatalf("execution lost: %+v", ds[0])
	}
	now := time.Now()
	finished := ds[0]
	finished.BuildStatus, finished.RolloutStatus, finished.FinishedAt, finished.StackShape = domain.PhaseSucceeded, domain.PhaseSucceeded, &now, "applied-shape"
	if err := s.CompleteDeployment(ctx, finished); err != nil {
		t.Fatal(err)
	}
	applied, err := s.GetAppByID(ctx, a.ID)
	if err != nil || applied.Status != domain.AppStatusActive || applied.ShapeHash != "applied-shape" {
		t.Fatalf("completion: %+v %v", applied, err)
	}
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- s.WithWorkerLock(ctx, "test/app", func(context.Context) error { close(held); <-release; return nil })
	}()
	<-held
	err = s.WithWorkerLock(ctx, "test/app", func(context.Context) error { t.Error("overlapping worker acquired lock"); return nil })
	close(release)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("worker contention: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.WithWorkerLock(ctx, "test/app", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	hour := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.RecordUsageInterval(ctx, u.WorkspaceID, a.ID, hour, domain.TierStandard, 256, 1); err != nil {
				t.Errorf("usage: %v", err)
			}
		}()
	}
	wg.Wait()
	if err := s.RecordUsageInterval(ctx, u.WorkspaceID, a.ID, hour.Add(time.Hour), domain.TierStandard, 1024, 1); err != nil {
		t.Fatal(err)
	}
	rows, err := s.SumUsage(ctx, u.WorkspaceID, hour.Add(-12*time.Hour), hour.Add(12*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("resize must preserve both prices: %+v", rows)
	}
	for _, r := range rows {
		if r.Hours != 1 {
			t.Fatalf("duplicate billed interval: %+v", rows)
		}
	}
}
