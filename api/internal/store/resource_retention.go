package store

import (
	"context"
	"fmt"
	"time"

	"airstrip/api/internal/domain"
)

// ReserveRoutingKeys serializes capacity reservations before any KVS writes.
// Budget includes unpublished reservations; provider usage covers legacy keys.
func (s *Store) ReserveRoutingKeys(ctx context.Context, app, artifact string, values, objects map[string]string, providerBytes int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('edge/capacity',0))`); err != nil {
		return err
	}
	var used, appUsed int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(octet_length(key)+octet_length(value)),0),coalesce(sum(octet_length(key)+octet_length(value)) FILTER(WHERE app_id=$1),0) FROM edge_route_keys`, app).Scan(&used, &appUsed); err != nil {
		return err
	}
	var added int64
	for k, v := range values {
		if len(k) > 512 || len(v) > 1024 {
			return fmt.Errorf("asset route exceeds the edge key/value size limit")
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM edge_route_keys WHERE key=$1)`, k).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			added += int64(len(k) + len(v))
		}
	}
	if max(used, providerBytes)+added > 4*1024*1024 {
		return fmt.Errorf("edge routing capacity reached; publication was not switched")
	}
	if appUsed+added > 512*1024 {
		return fmt.Errorf("this app exceeds its 512 KiB route-manifest allowance")
	}
	for k, v := range values {
		if _, err := tx.Exec(ctx, `INSERT INTO edge_route_keys(key,app_id,value,object_key,owners) VALUES($1,$2,$3,$4,ARRAY[$5]) ON CONFLICT(key) DO UPDATE SET last_seen=now(),owners=CASE WHEN $5=ANY(edge_route_keys.owners) THEN edge_route_keys.owners ELSE array_append(edge_route_keys.owners,$5) END`, k, app, v, objects[k], artifact); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type ExpiredRoute struct{ Key, ObjectKey string }

func (s *Store) ExpiredRoutingKeys(ctx context.Context, before time.Time) ([]ExpiredRoute, error) {
	rows, err := s.pool.Query(ctx, `SELECT key,object_key FROM edge_route_keys k WHERE last_seen<$1 AND NOT EXISTS(SELECT 1 FROM deployments d WHERE d.artifact=ANY(k.owners) AND (d.finished_at IS NULL OR (d.rollout_status='succeeded' AND NOT d.superseded))) ORDER BY last_seen LIMIT 500`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExpiredRoute
	for rows.Next() {
		var k ExpiredRoute
		if err := rows.Scan(&k.Key, &k.ObjectKey); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
func (s *Store) DeleteRoutingKey(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM edge_route_keys WHERE key=$1`, key)
	return err
}
func (s *Store) PrunableDeployments(ctx context.Context, before time.Time) ([]domain.Deployment, error) {
	rows, err := s.pool.Query(ctx, `WITH ranked AS (SELECT id,row_number() OVER(PARTITION BY app_id ORDER BY number DESC) AS rank FROM deployments) SELECT `+deployCols+` FROM deployments WHERE id IN (SELECT id FROM ranked WHERE rank>10) AND finished_at IS NOT NULL AND finished_at<$1 AND (superseded OR rollout_status<>'succeeded') AND execution->>'resourcesPrunedAt' IS NULL ORDER BY started_at,number LIMIT 100`, before)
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
func (s *Store) ArtifactReferenced(ctx context.Context, artifact, excludingID string) (bool, error) {
	var used bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM deployments WHERE artifact=$1 AND id<>$2 AND execution->>'resourcesPrunedAt' IS NULL)`, artifact, excludingID).Scan(&used)
	return used, err
}

func (s *Store) AppRoutingKeys(ctx context.Context, id string) ([]ExpiredRoute, error) {
	rows, err := s.pool.Query(ctx, `SELECT key,object_key FROM edge_route_keys WHERE app_id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExpiredRoute
	for rows.Next() {
		var k ExpiredRoute
		if err := rows.Scan(&k.Key, &k.ObjectKey); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
func (s *Store) AppReleaseIDs(ctx context.Context, id string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM deployments WHERE app_id=$1 AND (execution->>'runtime'='serverless' OR execution->'release' IS NOT NULL) AND execution->>'resourcesPrunedAt' IS NULL`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
