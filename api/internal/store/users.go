package store

import (
	"context"

	"runway/api/internal/domain"
)

const userCols = `id, email, name, role, created_at, last_seen`

func scanUser(row interface{ Scan(...any) error }) (domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.CreatedAt, &u.LastSeen)
	return u, wrapNotFound(err)
}

// UpsertUser records a sign-in. The very first user to sign in becomes an
// admin so the platform is usable before anyone edits roles; every later
// user starts as a member unless bootstrapAdmin is true.
func (s *Store) UpsertUser(ctx context.Context, email, name string, bootstrapAdmin bool) (domain.User, error) {
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil {
		return domain.User{}, err
	}
	role := domain.RoleMember
	if count == 0 || bootstrapAdmin {
		role = domain.RoleAdmin
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO users (id, email, name, role)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (email) DO UPDATE SET
			name = EXCLUDED.name,
			last_seen = now(),
			role = CASE WHEN $5 THEN 'admin' ELSE users.role END
		RETURNING `+userCols, NewID(), email, name, role, bootstrapAdmin)
	return scanUser(row)
}

func (s *Store) GetUser(ctx context.Context, id string) (domain.User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) SetUserRole(ctx context.Context, id string, role domain.Role) error {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET role = $2 WHERE id = $1`, id, role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
