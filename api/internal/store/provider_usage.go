package store

import (
	"context"
	"fmt"
	"math"
	"time"

	"airstrip/api/internal/domain"
	"github.com/jackc/pgx/v5"
)

// Provider totals can arrive late. Only the positive difference becomes a new
// ledger event; retries and overlapping collectors cannot charge the total twice.
// A provider correction downwards requires reconciliation, never silent loss.
func (s *Store) ObserveUsage(ctx context.Context, e domain.UsageEvent) error {
	if e.ID == "" || e.WorkspaceID == "" || e.AppID == "" || e.OccurredAt.IsZero() || e.Quantity < 0 || math.IsNaN(e.Quantity) || math.IsInf(e.Quantity, 0) {
		return fmt.Errorf("invalid usage observation")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := observeUsageTx(ctx, tx, e); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func observeUsageTx(ctx context.Context, tx pgx.Tx, e domain.UsageEvent) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "observation/"+e.ID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO usage_observations(id,workspace_id,app_id,metric,occurred_at,quantity) VALUES($1,$2,$3,$4,$5,0) ON CONFLICT DO NOTHING`, e.ID, e.WorkspaceID, e.AppID, e.Metric, e.OccurredAt)
	if err != nil {
		return err
	}
	var prev float64
	var same bool
	if err = tx.QueryRow(ctx, `SELECT quantity::float8,workspace_id=$2 AND app_id=$3 AND metric=$4 AND occurred_at=$5 FROM usage_observations WHERE id=$1`, e.ID, e.WorkspaceID, e.AppID, e.Metric, e.OccurredAt).Scan(&prev, &same); err != nil {
		return err
	}
	if !same || e.Quantity < prev {
		return fmt.Errorf("usage observation changed identity or decreased; reconciliation required")
	}
	if e.Quantity == prev {
		return nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO usage_events(id,workspace_id,app_id,metric,occurred_at,quantity,micro_usd_per_unit,metadata,billable) SELECT $1||'/'||$6::numeric::text,$2,$3,$4,$5,$6::numeric-$7::numeric,CASE WHEN coalesce((SELECT exempt FROM billing_exemption_history WHERE workspace_id=$2 AND effective_at<=$5 ORDER BY effective_at DESC LIMIT 1),false) THEN 0 ELSE coalesce((SELECT h.micro_usd_per_unit FROM billing_price_history h WHERE h.metric=$4 AND h.effective_at<=$5 ORDER BY effective_at DESC LIMIT 1),0) END,jsonb_build_object('source',$1),NOT coalesce((SELECT exempt FROM billing_exemption_history WHERE workspace_id=$2 AND effective_at<=$5 ORDER BY effective_at DESC LIMIT 1),false) FROM billing_prices WHERE metric=$4`, e.ID, e.WorkspaceID, e.AppID, e.Metric, e.OccurredAt, e.Quantity, prev)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("unregistered usage metric %s", e.Metric)
	}
	if _, err = tx.Exec(ctx, `UPDATE usage_observations SET quantity=$2 WHERE id=$1`, e.ID, e.Quantity); err != nil {
		return err
	}
	return nil
}
func (s *Store) UsageCheckpoint(ctx context.Context, id string, fallback time.Time) (time.Time, error) {
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT observed_until FROM usage_checkpoints WHERE id=$1),greatest($2::timestamptz,(SELECT min(effective_at) FROM billing_price_history)))`, id, fallback).Scan(&at)
	return at, err
}
func (s *Store) SaveUsageCheckpoint(ctx context.Context, id string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO usage_checkpoints(id,observed_until) VALUES($1,$2) ON CONFLICT(id) DO UPDATE SET observed_until=greatest(usage_checkpoints.observed_until,$2),checked_at=now()`, id, at)
	return err
}
func (s *Store) UnmeteredBuilds(ctx context.Context) ([]domain.Deployment, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+deployCols+` FROM deployments d WHERE build_id<>'' AND finished_at IS NOT NULL AND NOT EXISTS(SELECT 1 FROM usage_observations u WHERE u.id='build/'||d.build_id) ORDER BY started_at LIMIT 100`)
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
