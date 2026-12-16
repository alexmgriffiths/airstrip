package store

import (
	"airstrip/api/internal/domain"
	"context"
	"fmt"
	"time"
)

func (s *Store) ConfigureBillingContract(ctx context.Context, minimum float64) error {
	if minimum <= 0 {
		return fmt.Errorf("monthly usage credit must be positive")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('billing/contract',0))`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO billing_contract_config VALUES(true,$1) ON CONFLICT(singleton) DO NOTHING`, minimum); err != nil {
		return err
	}
	var same bool
	if err = tx.QueryRow(ctx, `SELECT minimum_usd=$1 FROM billing_contract_config WHERE singleton`, minimum).Scan(&same); err != nil {
		return err
	}
	if !same {
		var contracted bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_collection_config)`).Scan(&contracted); err != nil {
			return err
		}
		if contracted {
			return fmt.Errorf("monthly credit is already contracted; migrate existing subscriptions before changing it")
		}
		if _, err = tx.Exec(ctx, `SELECT advance_resource(id,clock_timestamp()) FROM usage_resources ORDER BY id`); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE billing_contract_config SET minimum_usd=$1`, minimum); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO billing_limit_history SELECT workspace_id,clock_timestamp(),CASE WHEN allow_overages THEN cap_usd ELSE $1 END*1000000 FROM workspace_billing`, minimum); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO billing_limit_history SELECT workspace_id,clock_timestamp(),CASE WHEN allow_overages THEN cap_usd ELSE $1 END*1000000 FROM workspace_billing b WHERE NOT EXISTS(SELECT 1 FROM billing_limit_history h WHERE h.workspace_id=b.workspace_id)`, minimum); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) SetBillingOverages(ctx context.Context, ws string, enabled bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT advance_resource(id,clock_timestamp()) FROM usage_resources WHERE workspace_id=$1 ORDER BY id`, ws); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_billing(workspace_id,allow_overages) VALUES($1,$2) ON CONFLICT(workspace_id) DO UPDATE SET allow_overages=$2,updated_at=clock_timestamp()`, ws, enabled); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) AuthorizedUsageTotal(ctx context.Context, ws string, from, to time.Time) (float64, error) {
	var total float64
	err := s.pool.QueryRow(ctx, `SELECT (authorized_month_usage($1,$2,$3)/1000000)::float8`, ws, from, to).Scan(&total)
	return total, err
}

func (s *Store) UsageFreshness(ctx context.Context, ws string) ([]domain.UsageFreshness, error) {
	rows, err := s.pool.Query(ctx, `SELECT i.app_id,c.observed_until,c.checked_at,greatest(i.created_at,(SELECT min(started_at) FROM usage_runtime_inventory r WHERE r.app_id=i.app_id)) FROM usage_app_inventory i LEFT JOIN usage_checkpoints c ON c.id='provider/'||i.app_id WHERE i.workspace_id=$1 AND EXISTS(SELECT 1 FROM usage_runtime_inventory r WHERE r.app_id=i.app_id) AND (i.deleted_at IS NULL OR i.deleted_at>now()-interval '14 days') ORDER BY i.app_id`, ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageFreshness{}
	for rows.Next() {
		var v domain.UsageFreshness
		var created time.Time
		if err := rows.Scan(&v.Source, &v.ObservedUntil, &v.CheckedAt, &created); err != nil {
			return nil, err
		}
		v.Status = "pending"
		if time.Since(created) > 4*time.Hour {
			v.Status = "stale"
		}
		if v.ObservedUntil != nil {
			v.Status = "delayed"
			if time.Since(*v.ObservedUntil) < 2*time.Hour {
				v.Status = "current"
			}
			if time.Since(*v.ObservedUntil) > 4*time.Hour {
				v.Status = "stale"
			}
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
