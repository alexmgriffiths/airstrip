package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"airstrip/api/internal/domain"
)

func TestIntegrationJobUsageSurvivesDeletionAndReplay(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "jobledger", false)
	a := domain.App{WorkspaceID: u.WorkspaceID, OwnerID: u.ID, Name: "jobledger", RepoID: 7, RepoFullName: "org/job", InstallationID: 1, DefaultBranch: "main", Builder: domain.BuilderBuildpacks, Port: 3000, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	if err := s.CreateApp(ctx, &a); err != nil {
		t.Fatal(err)
	}
	task := domain.JobUsage{TaskARN: "arn:aws:ecs:us-east-1:123456789012:task/test/example", CPU: 256, CreatedAt: a.CreatedAt.Add(time.Second), StartedAt: a.CreatedAt.Add(2 * time.Second), StoppedAt: a.CreatedAt.Add(122 * time.Second)}
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"job_vcpu_seconds": .01}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM apps WHERE id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	// Move deletion after task creation without sleeps or changing ownership.
	if _, err := s.pool.Exec(ctx, `UPDATE usage_app_inventory SET deleted_at=$2 WHERE app_id=$1`, a.ID, task.StoppedAt); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.ObserveJobUsage(ctx, a.Slug, task); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var quantity float64
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(sum(quantity),0)::float8,count(*) FROM usage_events WHERE app_id=$1 AND metric='job_vcpu_seconds'`, a.ID).Scan(&quantity, &count); err != nil {
		t.Fatal(err)
	}
	if quantity != 30 || count != 1 {
		t.Fatalf("replay double billed or deletion lost evidence: %v %d", quantity, count)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM job_usage_evidence WHERE app_id=$1`, a.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("missing evidence: %d %v", count, err)
	}
	changed := task
	changed.CPU = 512
	if err := s.ObserveJobUsage(ctx, a.Slug, changed); err == nil {
		t.Fatal("conflicting terminal evidence silently repriced")
	}
	changed = task
	changed.TaskARN += "-late"
	changed.CreatedAt = task.StoppedAt.Add(time.Second)
	changed.StartedAt = changed.CreatedAt
	changed.StoppedAt = changed.CreatedAt.Add(time.Minute)
	if err := s.ObserveJobUsage(ctx, a.Slug, changed); err == nil {
		t.Fatal("task created after deletion attributed silently")
	}
	a.ID = NewID()
	if err := s.CreateApp(ctx, &a); !errors.Is(err, ErrSlugTaken) {
		t.Fatalf("deleted slug can be reassigned: %v", err)
	}
}

func TestIntegrationJobUsageTransactionAndLegacyObservation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	if _, err := s.pool.Exec(ctx, `INSERT INTO usage_app_inventory VALUES('app','ws','demo',$1,NULL)`, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	task := domain.JobUsage{TaskARN: "task/legacy", CPU: 1024, CreatedAt: at, StartedAt: at.Add(time.Second), StoppedAt: at.Add(11 * time.Second)}
	if err := s.ObserveJobUsage(ctx, "demo", task); err == nil {
		t.Fatal("missing pricing should fail")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM job_usage_evidence`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed transaction retained evidence: %d %v", count, err)
	}
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"job_vcpu_seconds": 0}); err != nil {
		t.Fatal(err)
	}
	legacy := domain.UsageEvent{ID: "job/" + task.TaskARN, WorkspaceID: "ws", AppID: "app", Metric: "job_vcpu_seconds", OccurredAt: task.StartedAt, Quantity: 10}
	if err := s.ObserveUsage(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if err := s.ObserveJobUsage(ctx, "demo", task); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM usage_events`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy poll and event charged twice: %d %v", count, err)
	}
	task.TaskARN = "task/never-started"
	task.StartedAt = time.Time{}
	if err := s.ObserveJobUsage(ctx, "demo", task); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM usage_events`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("never-started task charged execution: %d %v", count, err)
	}
	task.TaskARN = "task/invalid"
	task.StoppedAt = task.CreatedAt.Add(-time.Second)
	if err := s.ObserveJobUsage(ctx, "demo", task); err == nil {
		t.Fatal("negative duration accepted")
	}
}
