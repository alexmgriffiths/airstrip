package store

import (
	"context"

	"airstrip/api/internal/domain"
)

const userCols = `id, coalesce(github_id, 0), login, email, name, avatar_url, operator, coalesce(current_workspace_id, ''), created_at, last_seen`

func scanUser(row interface{ Scan(...any) error }) (domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.GitHubID, &u.Login, &u.Email, &u.Name, &u.AvatarURL, &u.Operator, &u.CurrentWorkspaceID, &u.CreatedAt, &u.LastSeen)
	return u, wrapNotFound(err)
}

// GitHubProfile is what a sign-in learned about the user.
type GitHubProfile struct {
	ID        int64
	Login     string
	Email     string // primary verified address, lowercase
	Name      string
	AvatarURL string
}

// UpsertGitHubUser records a sign-in. The row is matched by GitHub id first
// and by email second (a user from before GitHub sign-in existed, whose row
// has no GitHub id yet), so nobody loses their apps when the login method
// changes. With operator true the user becomes an operator; false leaves
// the flag as it is, so the bootstrap list only ever adds.
func (s *Store) UpsertGitHubUser(ctx context.Context, p GitHubProfile, operator bool) (domain.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var id string
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE github_id = $1`, p.ID).Scan(&id)
	if err != nil {
		err = tx.QueryRow(ctx, `SELECT id FROM users WHERE github_id IS NULL AND lower(email) = lower($1)`, p.Email).Scan(&id)
	}
	if err != nil {
		id = NewID()
		_, err = tx.Exec(ctx, `INSERT INTO users (id, github_id, login, email, name, avatar_url, operator) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			id, p.ID, p.Login, p.Email, p.Name, p.AvatarURL, operator)
	} else {
		_, err = tx.Exec(ctx, `UPDATE users SET github_id = $2, login = $3, email = $4, name = $5, avatar_url = $6, operator = operator OR $7, last_seen = now() WHERE id = $1`,
			id, p.ID, p.Login, p.Email, p.Name, p.AvatarURL, operator)
	}
	if err != nil {
		if isUniqueViolation(err) {
			return domain.User{}, ErrConflict
		}
		return domain.User{}, err
	}
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
	if err != nil {
		return domain.User{}, err
	}
	return u, tx.Commit(ctx)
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

// SetUserOperator grants or revokes the platform operator flag.
func (s *Store) SetUserOperator(ctx context.Context, id string, operator bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET operator = $2 WHERE id = $1`, id, operator)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetCurrentWorkspace remembers which workspace the user is working in.
func (s *Store) SetCurrentWorkspace(ctx context.Context, userID, workspaceID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET current_workspace_id = nullif($2, '') WHERE id = $1`, userID, workspaceID)
	return err
}
