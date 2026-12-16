package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"airstrip/api/internal/domain"
)

const cronJobCols = `id, app_id, name, schedule, schedule_expr, schedule_text, command, timeout_minutes, enabled, created_by, created_at, updated_at`

func scanCronJob(row pgx.Row) (domain.CronJob, error) {
	var j domain.CronJob
	err := row.Scan(&j.ID, &j.AppID, &j.Name, &j.Schedule, &j.ScheduleExpr, &j.ScheduleText, &j.Command, &j.TimeoutMinutes, &j.Enabled, &j.CreatedBy, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

func (s *Store) CreateCronJob(ctx context.Context, j *domain.CronJob) error {
	j.ID = NewID()
	now := time.Now()
	j.CreatedAt, j.UpdatedAt = now, now
	_, err := s.pool.Exec(ctx, `
		INSERT INTO cron_jobs (id, app_id, name, schedule, schedule_expr, schedule_text, command, timeout_minutes, enabled, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`,
		j.ID, j.AppID, j.Name, j.Schedule, j.ScheduleExpr, j.ScheduleText, j.Command, j.TimeoutMinutes, j.Enabled, j.CreatedBy, now)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrConflict
	}
	return err
}

func (s *Store) UpdateCronJob(ctx context.Context, j domain.CronJob) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE cron_jobs SET schedule=$3, schedule_expr=$4, schedule_text=$5, command=$6, timeout_minutes=$7, enabled=$8, updated_at=now()
		WHERE app_id=$1 AND name=$2`,
		j.AppID, j.Name, j.Schedule, j.ScheduleExpr, j.ScheduleText, j.Command, j.TimeoutMinutes, j.Enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteCronJob(ctx context.Context, appID, name string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM cron_jobs WHERE app_id=$1 AND name=$2`, appID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetCronJob(ctx context.Context, appID, name string) (domain.CronJob, error) {
	return scanCronJob(s.pool.QueryRow(ctx, `SELECT `+cronJobCols+` FROM cron_jobs WHERE app_id=$1 AND name=$2`, appID, name))
}

// ListCronJobs returns an app's jobs by name. appID "" means every app.
func (s *Store) ListCronJobs(ctx context.Context, appID string) ([]domain.CronJob, error) {
	q := `SELECT ` + cronJobCols + ` FROM cron_jobs `
	args := []any{}
	if appID != "" {
		q += `WHERE app_id=$1 `
		args = append(args, appID)
	}
	rows, err := s.pool.Query(ctx, q+`ORDER BY app_id, name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CronJob{}
	for rows.Next() {
		j, err := scanCronJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// --- runs --------------------------------------------------------------------

// UpsertCronRun records a run keyed by its task ARN. Trigger and actor are
// written once (the manual "run now" path inserts them first; the watcher's
// later upserts keep them), and a timed-out verdict is never downgraded.
func (s *Store) UpsertCronRun(ctx context.Context, r domain.CronRun) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO cron_runs (task_arn, app_id, job_name, trigger, triggered_by, status, exit_code, reason, started_at, stopped_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (task_arn) DO UPDATE SET
			status     = CASE WHEN cron_runs.status = 'timed_out' THEN cron_runs.status ELSE EXCLUDED.status END,
			exit_code  = COALESCE(EXCLUDED.exit_code, cron_runs.exit_code),
			reason     = CASE WHEN cron_runs.status = 'timed_out' THEN cron_runs.reason ELSE EXCLUDED.reason END,
			started_at = LEAST(cron_runs.started_at, EXCLUDED.started_at),
			stopped_at = COALESCE(EXCLUDED.stopped_at, cron_runs.stopped_at)`,
		r.TaskARN, r.AppID, r.JobName, r.Trigger, r.TriggeredBy, r.Status, r.ExitCode, r.Reason, r.StartedAt, r.StoppedAt)
	return err
}

func (s *Store) ListCronRuns(ctx context.Context, appID string, limit int) ([]domain.CronRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT task_arn, app_id, job_name, trigger, triggered_by, status, exit_code, reason, started_at, stopped_at
		FROM cron_runs WHERE app_id=$1 ORDER BY started_at DESC LIMIT $2`, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CronRun{}
	for rows.Next() {
		var r domain.CronRun
		if err := rows.Scan(&r.TaskARN, &r.AppID, &r.JobName, &r.Trigger, &r.TriggeredBy, &r.Status, &r.ExitCode, &r.Reason, &r.StartedAt, &r.StoppedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRunningCronRuns is what the watcher reconciles against ECS.
func (s *Store) ListRunningCronRuns(ctx context.Context) ([]domain.CronRun, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT task_arn, app_id, job_name, trigger, triggered_by, status, exit_code, reason, started_at, stopped_at
		FROM cron_runs WHERE status = 'running' ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CronRun{}
	for rows.Next() {
		var r domain.CronRun
		if err := rows.Scan(&r.TaskARN, &r.AppID, &r.JobName, &r.Trigger, &r.TriggeredBy, &r.Status, &r.ExitCode, &r.Reason, &r.StartedAt, &r.StoppedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) PruneCronRuns(ctx context.Context, olderThan time.Duration) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM cron_runs WHERE started_at < $1`, time.Now().Add(-olderThan))
	return err
}
