package store

import (
	"context"
	"encoding/json"
	"time"
)

// --- database guard ----------------------------------------------------------

// SetAppDBState records where the app's database stands with the guard.
// until is when a notice or cooldown ends (nil for ok and suspended).
func (s *Store) SetAppDBState(ctx context.Context, id, state string, until *time.Time, reason string) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET db_state=$2, db_state_until=$3, db_state_reason=$4 WHERE id=$1`, id, state, until, reason)
	return err
}

func (s *Store) SetAppDBReadOnly(ctx context.Context, id string, on bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET db_read_only=$2 WHERE id=$1`, id, on)
	return err
}

func (s *Store) SetAppDBSize(ctx context.Context, id string, bytes int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET db_size_bytes=$2, db_measured_at=$3 WHERE id=$1`, id, bytes, at)
	return err
}

// AddDBIncident records one rung the guard climbed for an app.
func (s *Store) AddDBIncident(ctx context.Context, appID, kind string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO db_incidents (app_id, kind, detail) VALUES ($1, $2, $3)`, appID, kind, raw)
	return err
}

// CountDBIncidents counts an app's incidents of one kind (any kind when
// kind is "") since a moment.
func (s *Store) CountDBIncidents(ctx context.Context, appID, kind string, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM db_incidents WHERE app_id = $1 AND ($2 = '' OR kind = $2) AND at >= $3`, appID, kind, since).Scan(&n)
	return n, err
}

// LastDBIncident is when an app's most recent incident of one kind
// happened; the zero time when there is none.
func (s *Store) LastDBIncident(ctx context.Context, appID, kind string) (time.Time, error) {
	var at *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT max(at) FROM db_incidents WHERE app_id = $1 AND kind = $2`, appID, kind).Scan(&at); err != nil {
		return time.Time{}, err
	}
	if at == nil {
		return time.Time{}, nil
	}
	return *at, nil
}

func (s *Store) PruneDBIncidents(ctx context.Context, olderThan time.Duration) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM db_incidents WHERE at < $1`, time.Now().Add(-olderThan))
	return err
}
