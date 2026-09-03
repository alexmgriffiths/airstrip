package store

import (
	"context"

	"runway/api/internal/domain"
)

func (s *Store) ListScanAllowlist(ctx context.Context) ([]domain.ScanAllow, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, note, added_by, added_at FROM scan_allowlist ORDER BY added_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ScanAllow{}
	for rows.Next() {
		var r domain.ScanAllow
		if err := rows.Scan(&r.ID, &r.Note, &r.AddedBy, &r.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddScanAllow upserts one id; a repeat keeps the newest note and author.
func (s *Store) AddScanAllow(ctx context.Context, id, note, addedBy string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO scan_allowlist (id, note, added_by) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET note = EXCLUDED.note, added_by = EXCLUDED.added_by, added_at = now()`, id, note, addedBy)
	return err
}

func (s *Store) RemoveScanAllow(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM scan_allowlist WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
