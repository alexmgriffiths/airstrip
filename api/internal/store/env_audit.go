package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"runway/api/internal/domain"
)

// --- env vars (keys only) ----------------------------------------------------

func (s *Store) UpsertEnvVar(ctx context.Context, appID, key, updatedBy string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO env_vars (app_id, key, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (app_id, key) DO UPDATE SET updated_by = EXCLUDED.updated_by, updated_at = now()`,
		appID, key, updatedBy)
	return err
}

func (s *Store) DeleteEnvVar(ctx context.Context, appID, key string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM env_vars WHERE app_id = $1 AND key = $2`, appID, key)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListEnvVars(ctx context.Context, appID string) ([]domain.EnvVar, error) {
	rows, err := s.pool.Query(ctx, `SELECT app_id, key, updated_by, updated_at FROM env_vars WHERE app_id = $1 ORDER BY key`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.EnvVar{}
	for rows.Next() {
		var v domain.EnvVar
		if err := rows.Scan(&v.AppID, &v.Key, &v.UpdatedBy, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// --- audit -------------------------------------------------------------------

func (s *Store) Audit(ctx context.Context, ev domain.AuditEvent) error {
	detail, err := json.Marshal(ev.Detail)
	if err != nil {
		return err
	}
	if ev.Detail == nil {
		detail = []byte("{}")
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO audit_log (actor_id, actor_email, action, app_id, app_name, detail)
		VALUES (nullif($1, ''), $2, $3, nullif($4, ''), nullif($5, ''), $6)`,
		ev.ActorID, ev.ActorEmail, ev.Action, ev.AppID, ev.AppName, detail)
	return err
}

// ListAuditByAction returns the newest events of one action across the platform.
func (s *Store) ListAuditByAction(ctx context.Context, action string, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `SELECT id, at, coalesce(actor_id, ''), actor_email, action, coalesce(app_id, ''), coalesce(app_name, ''), detail
		FROM audit_log WHERE action = $2 ORDER BY at DESC LIMIT $1`, limit, action)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAuditRows(rows)
}

// ListAudit returns events for one app (appID set) or the whole platform
// (appID empty), newest first.
func (s *Store) ListAudit(ctx context.Context, appID string, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT id, at, coalesce(actor_id, ''), actor_email, action, coalesce(app_id, ''), coalesce(app_name, ''), detail FROM audit_log `
	args := []any{limit}
	if appID != "" {
		q += `WHERE app_id = $2 `
		args = append(args, appID)
	}
	q += `ORDER BY at DESC LIMIT $1`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAuditRows(rows)
}

func scanAuditRows(rows pgx.Rows) ([]domain.AuditEvent, error) {
	out := []domain.AuditEvent{}
	for rows.Next() {
		var ev domain.AuditEvent
		var raw []byte
		if err := rows.Scan(&ev.ID, &ev.At, &ev.ActorID, &ev.ActorEmail, &ev.Action, &ev.AppID, &ev.AppName, &raw); err != nil {
			return nil, err
		}
		ev.Detail = map[string]any{}
		_ = json.Unmarshal(raw, &ev.Detail)
		out = append(out, ev)
	}
	return out, rows.Err()
}
