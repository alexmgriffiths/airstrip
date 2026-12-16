package store

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"

	"airstrip/api/internal/domain"
)

const deployCols = `id, app_id, number, commit_sha, commit_message, trigger, triggered_by,
	build_id, build_status, image_uri, scan_passed, scan_findings, scan_blocked, scan_warn_only, rollout_status, stack_event, superseded, started_at, finished_at,
	artifact, output, execution`

func scanDeployment(row interface{ Scan(...any) error }) (domain.Deployment, error) {
	var d domain.Deployment
	var findings []byte
	var execution []byte
	var warnOnly string
	err := row.Scan(&d.ID, &d.AppID, &d.Number, &d.CommitSHA, &d.CommitMessage, &d.Trigger, &d.TriggeredBy,
		&d.BuildID, &d.BuildStatus, &d.ImageURI, &d.ScanPassed, &findings, &d.ScanBlocked, &warnOnly, &d.RolloutStatus, &d.StackEvent, &d.Superseded, &d.StartedAt, &d.FinishedAt,
		&d.Artifact, &d.Output, &execution)
	if err == nil {
		err = json.Unmarshal(execution, &d.Execution)
	}
	if err == nil && len(findings) > 0 {
		_ = json.Unmarshal(findings, &d.ScanFindings)
	}
	if err == nil {
		d.ScanWarnOnly = domain.ScanClasses(warnOnly)
	}
	return d, wrapNotFound(err)
}

// findingsJSON is the column value: NULL for none, so the common case costs nothing.
func findingsJSON(f []domain.ScanFinding) ([]byte, error) {
	if len(f) == 0 {
		return nil, nil
	}
	return json.Marshal(f)
}

// CreateDeployment assigns the next per-app number and inserts the row.
func (s *Store) CreateDeployment(ctx context.Context, d *domain.Deployment) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the app row so concurrent pushes get distinct numbers.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM apps WHERE id = $1 FOR UPDATE`, d.AppID); err != nil {
		return err
	}
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deployments WHERE app_id=$1 AND finished_at IS NULL)`, d.AppID).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return fmt.Errorf("%w: a deployment is already in progress", ErrConflict)
	}
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(number), 0) + 1 FROM deployments WHERE app_id = $1`, d.AppID).Scan(&d.Number); err != nil {
		return err
	}
	if d.ID == "" {
		d.ID = NewID()
	}
	findings, err := findingsJSON(d.ScanFindings)
	if err != nil {
		return err
	}
	row := tx.QueryRow(ctx, `
		INSERT INTO deployments (id, app_id, number, commit_sha, commit_message, trigger, triggered_by,
			build_id, build_status, image_uri, scan_passed, scan_findings, scan_warn_only, rollout_status, stack_event, artifact, output, execution)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		RETURNING `+deployCols,
		d.ID, d.AppID, d.Number, d.CommitSHA, d.CommitMessage, d.Trigger, d.TriggeredBy,
		d.BuildID, d.BuildStatus, d.ImageURI, d.ScanPassed, findings, domain.JoinScanClasses(d.ScanWarnOnly), d.RolloutStatus, d.StackEvent, d.Artifact, d.Output, executionJSON(*d))
	created, err := scanDeployment(row)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	*d = created
	return nil
}

func (s *Store) GetDeployment(ctx context.Context, appID string, number int) (domain.Deployment, error) {
	return scanDeployment(s.pool.QueryRow(ctx, `SELECT `+deployCols+` FROM deployments WHERE app_id = $1 AND number = $2`, appID, number))
}

func (s *Store) GetDeploymentByID(ctx context.Context, id string) (domain.Deployment, error) {
	return scanDeployment(s.pool.QueryRow(ctx, `SELECT `+deployCols+` FROM deployments WHERE id = $1`, id))
}

func (s *Store) ListDeployments(ctx context.Context, appID string, limit int) ([]domain.Deployment, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT `+deployCols+` FROM deployments WHERE app_id = $1 ORDER BY number DESC LIMIT $2`, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Deployment
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// LatestDeployment returns the newest deployment for an app, or ErrNotFound.
func (s *Store) LatestDeployment(ctx context.Context, appID string) (domain.Deployment, error) {
	return scanDeployment(s.pool.QueryRow(ctx, `SELECT `+deployCols+` FROM deployments WHERE app_id = $1 ORDER BY number DESC LIMIT 1`, appID))
}

// LiveDeployment returns the deployment currently serving traffic.
func (s *Store) LiveDeployment(ctx context.Context, appID string) (domain.Deployment, error) {
	return scanDeployment(s.pool.QueryRow(ctx, `
		SELECT `+deployCols+` FROM deployments
		WHERE app_id = $1 AND rollout_status = 'succeeded' AND NOT superseded
		ORDER BY number DESC LIMIT 1`, appID))
}

// ListInProgress returns every unfinished deployment across all apps, oldest
// first. The worker drives these.
func (s *Store) ListInProgress(ctx context.Context) ([]domain.Deployment, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+deployCols+` FROM deployments WHERE finished_at IS NULL ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Deployment
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// HasInProgress reports whether an app already has an unfinished deployment.
func (s *Store) HasInProgress(ctx context.Context, appID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deployments WHERE app_id = $1 AND finished_at IS NULL)`, appID).Scan(&exists)
	return exists, err
}

func (s *Store) UpdateDeployment(ctx context.Context, d domain.Deployment) error {
	return updateDeployment(ctx, s.pool, d)
}
func updateDeployment(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, d domain.Deployment) error {
	findings, err := findingsJSON(d.ScanFindings)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `
		UPDATE deployments SET build_id=$2, build_status=$3, image_uri=$4, scan_passed=$5, scan_findings=$6,
			scan_blocked=$7, rollout_status=$8, stack_event=$9, superseded=$10, finished_at=$11, artifact=$12, output=$13, execution=$14
		WHERE id = $1`,
		d.ID, d.BuildID, d.BuildStatus, d.ImageURI, d.ScanPassed, findings, d.ScanBlocked, d.RolloutStatus, d.StackEvent, d.Superseded, d.FinishedAt, d.Artifact, d.Output, executionJSON(d))
	return err
}

// SupersedeOthers marks every other successful deployment of the app as
// superseded once a new one goes live.
func (s *Store) SupersedeOthers(ctx context.Context, appID, liveID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE deployments SET superseded = true
		WHERE app_id = $1 AND id <> $2 AND rollout_status = 'succeeded' AND NOT superseded`, appID, liveID)
	return err
}

func executionJSON(d domain.Deployment) []byte { b, _ := json.Marshal(d.Execution); return b }

// CompleteDeployment atomically records the applied shape, live deployment and
// superseded history. A lost write leaves the worker able to retry publication.
func (s *Store) CompleteDeployment(ctx context.Context, d domain.Deployment) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM apps WHERE id=$1 FOR UPDATE`, d.AppID); err != nil {
		return err
	}
	if err := updateDeployment(ctx, tx, d); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE deployments SET superseded=true WHERE app_id=$1 AND id<>$2 AND rollout_status='succeeded' AND NOT superseded`, d.AppID, d.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE apps SET status=CASE WHEN status='new' THEN 'active' ELSE status END, shape_hash=CASE WHEN $2='' THEN shape_hash ELSE $2 END WHERE id=$1`, d.AppID, d.StackShape); err != nil {
		return err
	}
	if d.GenerationPlanned {
		if _, err := tx.Exec(ctx, `UPDATE resource_claims SET state='active',updated_at=now() WHERE deployment_id=$1 AND state='planned'`, d.ID); err != nil {
			return err
		}
	}
	if d.RolloutApp != nil {
		app := *d.RolloutApp
		snapshot, err := json.Marshal(app)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO usage_runtime_inventory(app_id,generation,snapshot) VALUES($1,$2,$3) ON CONFLICT(app_id,generation) DO UPDATE SET snapshot=$3`, app.ID, app.ResourceGeneration, snapshot); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE apps SET resource_generation=$2 WHERE id=$1`, app.ID, app.ResourceGeneration); err != nil {
			return err
		}
		metric, quantity := computeMetric(app, app.Replicas)

		active := 0
		if app.Replicas > 0 {
			active = 1
		}
		if _, err := tx.Exec(ctx, `SELECT meter_resource($1,$2,$3,'app_seconds',$4,clock_timestamp())`, "activity/"+app.ID, app.WorkspaceID, app.ID, active); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT meter_resource($1,$2,$3,$4,$5,clock_timestamp())`, "compute/"+app.ID, app.WorkspaceID, app.ID, metric, quantity); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}
