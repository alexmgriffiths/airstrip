package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"airstrip/api/internal/domain"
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
		INSERT INTO audit_log (workspace_id, actor_id, actor_email, action, app_id, app_name, detail)
		VALUES (nullif($1, ''), nullif($2, ''), $3, $4, nullif($5, ''), nullif($6, ''), $7)`,
		ev.WorkspaceID, ev.ActorID, ev.ActorEmail, ev.Action, ev.AppID, ev.AppName, detail)
	return err
}

const auditCols = `id, at, coalesce(workspace_id, ''), coalesce(actor_id, ''), actor_email, action, coalesce(app_id, ''), coalesce(app_name, ''), detail`

// ListAuditByAction returns the newest events of one action in a workspace
// (every workspace when workspaceID is empty).
func (s *Store) ListAuditByAction(ctx context.Context, workspaceID, action string, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `SELECT `+auditCols+` FROM audit_log
		WHERE action = $2 AND ($3 = '' OR workspace_id = $3) ORDER BY at DESC LIMIT $1`, limit, action, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAuditRows(rows)
}

// ListAudit returns events newest first: for one app (appID set), for one
// workspace (workspaceID set), or for the whole platform (both empty).
func (s *Store) ListAudit(ctx context.Context, workspaceID, appID string, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `SELECT `+auditCols+` FROM audit_log
		WHERE ($2 = '' OR workspace_id = $2) AND ($3 = '' OR app_id = $3) ORDER BY at DESC LIMIT $1`, limit, workspaceID, appID)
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
		if err := rows.Scan(&ev.ID, &ev.At, &ev.WorkspaceID, &ev.ActorID, &ev.ActorEmail, &ev.Action, &ev.AppID, &ev.AppName, &raw); err != nil {
			return nil, err
		}
		ev.Detail = map[string]any{}
		_ = json.Unmarshal(raw, &ev.Detail)
		out = append(out, ev)
	}
	return out, rows.Err()
}
