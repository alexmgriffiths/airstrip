package store

import (
	"context"

	"runway/api/internal/domain"
)

func (s *Store) ListAllowlist(ctx context.Context) ([]domain.AllowRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT pattern, note, added_by, added_at FROM repo_allowlist ORDER BY added_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AllowRule{}
	for rows.Next() {
		var r domain.AllowRule
		if err := rows.Scan(&r.Pattern, &r.Note, &r.AddedBy, &r.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AddAllowlist(ctx context.Context, pattern, note, addedBy string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO repo_allowlist (pattern, note, added_by) VALUES ($1, $2, $3)
		ON CONFLICT (pattern) DO UPDATE SET note = EXCLUDED.note, added_by = EXCLUDED.added_by, added_at = now()`,
		pattern, note, addedBy)
	return err
}

func (s *Store) RemoveAllowlist(ctx context.Context, pattern string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM repo_allowlist WHERE pattern = $1`, pattern)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
