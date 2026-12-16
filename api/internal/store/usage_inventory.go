package store

import (
	"airstrip/api/internal/domain"
	"context"
	"encoding/json"
	"time"
)

func (s *Store) UsageInventory(ctx context.Context) ([]domain.App, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON(r.app_id) r.snapshot||jsonb_build_object('HasStorage',EXISTS(SELECT 1 FROM usage_runtime_inventory old WHERE old.app_id=r.app_id AND old.snapshot->>'HasStorage'='true')) FROM usage_runtime_inventory r JOIN usage_app_inventory i ON i.app_id=r.app_id ORDER BY r.app_id,r.started_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.App
	for rows.Next() {
		var raw []byte
		var app domain.App
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &app); err != nil {
			return nil, err
		}
		out = append(out, app)
	}
	return out, rows.Err()
}
func (s *Store) UsageRuntimes(ctx context.Context, id string, from, to time.Time) ([]domain.App, error) {
	rows, err := s.pool.Query(ctx, `SELECT snapshot FROM usage_runtime_inventory WHERE app_id=$1 AND started_at<$3 AND (ended_at IS NULL OR ended_at>$2) ORDER BY started_at`, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.App
	for rows.Next() {
		var raw []byte
		var app domain.App
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &app); err != nil {
			return nil, err
		}
		out = append(out, app)
	}
	return out, rows.Err()
}

type UsageHostname struct {
	Hostname string
	From, To time.Time
}

func (s *Store) UsageHostnames(ctx context.Context, id string, from, to time.Time) ([]UsageHostname, error) {
	rows, err := s.pool.Query(ctx, `SELECT hostname,greatest(started_at,$2),least(coalesce(ended_at,$3),$3) FROM usage_domain_history WHERE app_id=$1 AND started_at<$3 AND (ended_at IS NULL OR ended_at>$2)`, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageHostname
	for rows.Next() {
		var host UsageHostname
		if err := rows.Scan(&host.Hostname, &host.From, &host.To); err != nil {
			return nil, err
		}
		out = append(out, host)
	}
	return out, rows.Err()
}

type UsageBuild struct {
	BuildID, AppID, WorkspaceID string
	StartedAt                   time.Time
}

func (s *Store) UnmeteredInventoryBuilds(ctx context.Context) ([]UsageBuild, error) {
	rows, err := s.pool.Query(ctx, `SELECT build_id,app_id,workspace_id,started_at FROM usage_build_inventory b WHERE NOT EXISTS(SELECT 1 FROM usage_observations u WHERE u.id='build/'||b.build_id) ORDER BY started_at LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageBuild
	for rows.Next() {
		var b UsageBuild
		if err := rows.Scan(&b.BuildID, &b.AppID, &b.WorkspaceID, &b.StartedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
