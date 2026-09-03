package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// TaskSighting is one running task's private address, seen now.
type TaskSighting struct {
	AppID   string
	IP      string
	TaskARN string
}

// RecordTaskIPs upserts every sighting, bumping last_seen on ones already
// known. One round trip regardless of count.
func (s *Store) RecordTaskIPs(ctx context.Context, sightings []TaskSighting) error {
	if len(sightings) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, t := range sightings {
		batch.Queue(`
			INSERT INTO app_task_ips (app_id, ip, task_arn)
			VALUES ($1, $2, $3)
			ON CONFLICT (app_id, ip, task_arn) DO UPDATE SET last_seen = now()`,
			t.AppID, t.IP, t.TaskARN)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range sightings {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

// PruneTaskIPs forgets addresses not seen for olderThan. Log retention is
// the ceiling on how far back a report can look anyway.
func (s *Store) PruneTaskIPs(ctx context.Context, olderThan time.Duration) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM app_task_ips WHERE last_seen < $1`, time.Now().Add(-olderThan))
	return err
}

// TaskIPsSince returns the distinct addresses an app's tasks have held at
// any point since the given time.
func (s *Store) TaskIPsSince(ctx context.Context, appID string, since time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ip FROM app_task_ips WHERE app_id = $1 AND last_seen >= $2 ORDER BY ip`, appID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		out = append(out, ip)
	}
	return out, rows.Err()
}
