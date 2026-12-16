package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"airstrip/api/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ReserveResources serializes competing admissions and commits the complete
// reservation atomically. Provider observations are lower bounds; planned
// resources may not be visible to AWS list APIs yet and always count as well.
func (s *Store) ReserveResources(ctx context.Context, region string, snapshot domain.QuotaSnapshot, claims []domain.ResourceClaim) error {
	if region == "" || snapshot.ObservedAt.IsZero() || time.Since(snapshot.ObservedAt) > 2*time.Minute || snapshot.ObservedAt.After(time.Now().Add(time.Minute)) {
		return fmt.Errorf("regional quota observation is missing or stale")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "quota/"+region); err != nil {
		return err
	}
	inserted := false
	for _, c := range claims {
		if c.ID == "" || c.AppID == "" || c.WorkspaceID == "" || c.DeploymentID == "" || c.Kind == "" || c.Name == "" || c.Region != region || len(c.Units) == 0 {
			return fmt.Errorf("invalid resource reservation")
		}
		for metric, n := range c.Units {
			limit, ok := snapshot.Limits[metric]
			used, observed := snapshot.Used[metric]
			if n < 0 || !ok || !observed || limit < 0 || used < 0 {
				return fmt.Errorf("quota %s is unavailable or invalid", metric)
			}
		}
		raw, err := json.Marshal(c.Units)
		if err != nil {
			return err
		}
		var same bool
		err = tx.QueryRow(ctx, `SELECT app_id=$2 AND workspace_id=$3 AND deployment_id=$4 AND region=$5 AND kind=$6 AND name=$7 AND units=$8::jsonb AND state<>'released' FROM resource_claims WHERE id=$1`, c.ID, c.AppID, c.WorkspaceID, c.DeploymentID, region, c.Kind, c.Name, raw).Scan(&same)
		if err == nil {
			if !same {
				return fmt.Errorf("resource reservation identity changed")
			}
			continue
		}
		if err != pgx.ErrNoRows {
			return err
		}
		inserted = true
		if _, err = tx.Exec(ctx, `INSERT INTO resource_claims(id,app_id,workspace_id,deployment_id,region,kind,name,units) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, c.ID, c.AppID, c.WorkspaceID, c.DeploymentID, region, c.Kind, c.Name, raw); err != nil {
			return err
		}
	}
	if !inserted {
		return tx.Commit(ctx)
	}
	rows, err := tx.Query(ctx, `SELECT item.key,coalesce(sum(item.value::bigint) FILTER(WHERE state='planned'),0),coalesce(sum(item.value::bigint) FILTER(WHERE state IN ('active','deleting')),0),coalesce(sum(item.value::bigint) FILTER(WHERE state IN ('active','deleting') AND updated_at>=$2::timestamptz-interval '2 minutes'),0) FROM resource_claims CROSS JOIN LATERAL jsonb_each_text(units) item WHERE region=$1 AND state<>'released' GROUP BY item.key`, region, snapshot.ObservedAt)
	if err != nil {
		return err
	}
	var quotaErr error
	for rows.Next() {
		var metric string
		var planned, active, uncertain int64
		if err := rows.Scan(&metric, &planned, &active, &uncertain); err != nil {
			rows.Close()
			return err
		}
		limit, ok := snapshot.Limits[metric]
		used, observed := snapshot.Used[metric]
		if !ok || !observed || limit < 0 || used < 0 || planned > limit || uncertain > limit-used || max(active, used+uncertain) > limit-planned {
			quotaErr = fmt.Errorf("regional capacity for %s is exhausted; deployment has not been admitted", metric)
			break
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if quotaErr != nil {
		return quotaErr
	}
	return tx.Commit(ctx)
}

func (s *Store) SetResourceClaimState(ctx context.Context, id, state, message string) error {
	if state != "active" && state != "deleting" && state != "released" {
		return fmt.Errorf("invalid resource claim state")
	}
	tag, err := s.pool.Exec(ctx, `WITH closed AS (UPDATE usage_runtime_inventory r SET ended_at=coalesce(ended_at,now()) FROM resource_claims c WHERE c.id=$1 AND c.kind='compute' AND c.state='deleting' AND $2='released' AND r.app_id=c.app_id AND r.generation=c.deployment_id) UPDATE resource_claims SET state=$2,last_error=$3,updated_at=now() WHERE id=$1 AND (state=$2 OR (state='planned' AND $2 IN ('active','deleting')) OR (state='active' AND $2='deleting') OR (state='deleting' AND $2='released'))`, id, state, message)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("resource claim transition rejected")
	}
	return nil
}

func (s *Store) ResourceClaims(ctx context.Context, appID string) ([]domain.ResourceClaim, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,app_id,workspace_id,deployment_id,region,kind,name,units,state,created_at FROM resource_claims WHERE state<>'released' AND ($1='' OR app_id=$1) ORDER BY updated_at,id`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ResourceClaim
	for rows.Next() {
		var c domain.ResourceClaim
		var raw []byte
		if err := rows.Scan(&c.ID, &c.AppID, &c.WorkspaceID, &c.DeploymentID, &c.Region, &c.Kind, &c.Name, &raw, &c.State, &c.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &c.Units); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ReserveCandidatePriority(ctx context.Context, id string) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('listener/priorities',0))`); err != nil {
		return 0, err
	}
	var priority int
	err = tx.QueryRow(ctx, `SELECT priority FROM candidate_listener_priorities WHERE id=$1`, id).Scan(&priority)
	if err == nil {
		return priority, tx.Commit(ctx)
	}
	if err != pgx.ErrNoRows {
		return 0, err
	}
	err = tx.QueryRow(ctx, `SELECT n FROM generate_series(50000,100,-1) n WHERE NOT EXISTS(SELECT 1 FROM candidate_listener_priorities p WHERE p.priority=n) AND NOT EXISTS(SELECT 1 FROM apps a WHERE a.rule_priority=n) LIMIT 1`).Scan(&priority)
	if err != nil {
		return 0, fmt.Errorf("no listener rule capacity: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO candidate_listener_priorities VALUES($1,$2)`, id, priority); err != nil {
		return 0, err
	}
	return priority, tx.Commit(ctx)
}
func (s *Store) ReleaseCandidatePriority(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM candidate_listener_priorities WHERE id=$1`, id)
	return err
}

// Only durable ownership plus an explicit deletion tombstone permits adopting
// an untracked cloud stack for cleanup. Missing database rows alone are not proof.
func (s *Store) DiscoverResource(ctx context.Context, region, name string, tags map[string]string) error {
	raw, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO resource_discoveries(region,name,tags) VALUES($1,$2,$3) ON CONFLICT(region,name) DO UPDATE SET tags=$3,last_seen=now()`, region, name, raw); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO resource_claims(id,app_id,workspace_id,deployment_id,region,kind,name,units,state)
 SELECT 'discovered/'||$1||'/'||$2,i.app_id,i.workspace_id,coalesce(nullif($5,''),'deleted'),$1,$6,$2,'{}','deleting'
 FROM usage_app_inventory i WHERE i.slug=$3 AND i.deleted_at IS NOT NULL AND ($4='' OR i.app_id=$4)
 AND NOT EXISTS(SELECT 1 FROM resource_claims WHERE region=$1 AND name=$2)
 ON CONFLICT DO NOTHING`, region, name, tags["app"], tags["app-id"], tags["deployment-id"], tags["resource-kind"])
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		if _, err = tx.Exec(ctx, `UPDATE resource_discoveries SET disposition='cleanup' WHERE region=$1 AND name=$2`, region, name); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) CleanupUnusedCandidatePriorities(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM candidate_listener_priorities p WHERE NOT EXISTS(SELECT 1 FROM resource_claims c WHERE c.deployment_id=p.id AND c.state<>'released') AND EXISTS(SELECT 1 FROM deployments d WHERE d.id=p.id AND d.finished_at IS NOT NULL AND d.rollout_status<>'succeeded')`)
	return err
}
