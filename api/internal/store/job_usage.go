package store

import (
	"context"
	"encoding/json"
	"fmt"

	"airstrip/api/internal/domain"
)

// ObserveJobUsage commits evidence and the corresponding ledger observation
// together. Polling, duplicate events and archive replay share the task ARN.
func (s *Store) ObserveJobUsage(ctx context.Context, slug string, task domain.JobUsage) error {
	if task.TaskARN == "" || slug == "" || task.CreatedAt.IsZero() || task.StoppedAt.IsZero() || task.CPU <= 0 || task.StoppedAt.Before(task.CreatedAt) || (!task.StartedAt.IsZero() && (task.StartedAt.Before(task.CreatedAt) || task.StoppedAt.Before(task.StartedAt))) {
		return fmt.Errorf("invalid terminal job usage evidence")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "job-evidence/"+task.TaskARN); err != nil {
		return err
	}
	var app, ws string
	err = tx.QueryRow(ctx, `SELECT i.app_id,i.workspace_id FROM usage_app_inventory i WHERE (i.slug=$1 OR EXISTS(SELECT 1 FROM resource_claims c WHERE c.app_id=i.app_id AND c.kind='compute' AND c.name LIKE '%-app-'||$1 AND c.created_at<=$2)) AND i.created_at<=$2 AND (i.deleted_at IS NULL OR i.deleted_at>=$2)`, slug, task.CreatedAt).Scan(&app, &ws)
	if err != nil {
		return fmt.Errorf("job ownership requires reconciliation: %w", err)
	}
	evidence, err := json.Marshal(task)
	if err != nil {
		return err
	}
	var conflict bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM job_usage_evidence WHERE task_arn=$1 AND (app_id<>$2 OR workspace_id<>$3 OR evidence<>$4::jsonb))`, task.TaskARN, app, ws, evidence).Scan(&conflict); err != nil {
		return err
	}
	if conflict {
		return fmt.Errorf("terminal job evidence changed; reconciliation required")
	}
	at, seconds := task.StartedAt, 0.0
	if at.IsZero() {
		at = task.CreatedAt
	} else {
		seconds = task.StoppedAt.Sub(at).Seconds() * float64(task.CPU) / 1024
	}
	if err = observeUsageTx(ctx, tx, domain.UsageEvent{ID: "job/" + task.TaskARN, WorkspaceID: ws, AppID: app, Metric: "job_vcpu_seconds", OccurredAt: at, Quantity: seconds}); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO job_usage_evidence(task_arn,app_id,workspace_id,evidence) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, task.TaskARN, app, ws, evidence); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
