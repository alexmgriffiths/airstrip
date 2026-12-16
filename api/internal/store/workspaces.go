package store

import (
	"context"
	"fmt"

	"airstrip/api/internal/domain"
)

const workspaceCols = `w.id, w.slug, w.name, coalesce(w.created_by, ''), w.created_at, w.scan_vulnerabilities, w.scan_secrets`

func scanWorkspace(row interface{ Scan(...any) error }) (domain.Workspace, error) {
	var w domain.Workspace
	err := row.Scan(&w.ID, &w.Slug, &w.Name, &w.CreatedBy, &w.CreatedAt, &w.ScanVulnerabilities, &w.ScanSecrets)
	return w, wrapNotFound(err)
}

// SetWorkspaceScanPolicy stores what the security scan does with each class
// of finding for this workspace's apps.
func (s *Store) SetWorkspaceScanPolicy(ctx context.Context, id string, vulnerabilities, secrets domain.ScanPolicy) error {
	if !vulnerabilities.Valid() || !secrets.Valid() {
		return fmt.Errorf("%w: scan policy must be warn or block", ErrConflict)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE workspaces SET scan_vulnerabilities = $2, scan_secrets = $3 WHERE id = $1`, id, vulnerabilities, secrets)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateWorkspace inserts the workspace with ownerID as its first owner and
// makes it the owner's current workspace. The slug is deduplicated by
// appending -2, -3, ... when it is taken.
func (s *Store) CreateWorkspace(ctx context.Context, w *domain.Workspace, ownerID string) error {
	if w.ID == "" {
		w.ID = NewID()
	}
	base := w.Slug
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for i := 1; ; i++ {
		slug := base
		if i > 1 {
			slug = fmt.Sprintf("%s-%d", base, i)
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workspaces WHERE slug = $1)`, slug).Scan(&taken); err != nil {
			return err
		}
		if !taken {
			w.Slug = slug
			break
		}
		if i > 50 {
			return fmt.Errorf("%w: no free slug for %q", ErrConflict, base)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workspaces (id, slug, name, created_by) VALUES ($1, $2, $3, nullif($4, ''))`, w.ID, w.Slug, w.Name, ownerID); err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return err
	}
	if ownerID != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, 'owner')`, w.ID, ownerID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET current_workspace_id = $2 WHERE id = $1`, ownerID, w.ID); err != nil {
			return err
		}
	}
	created, err := scanWorkspace(tx.QueryRow(ctx, `SELECT `+workspaceCols+` FROM workspaces w WHERE w.id = $1`, w.ID))
	if err != nil {
		return err
	}
	*w = created
	return tx.Commit(ctx)
}

func (s *Store) GetWorkspace(ctx context.Context, id string) (domain.Workspace, error) {
	return scanWorkspace(s.pool.QueryRow(ctx, `SELECT `+workspaceCols+` FROM workspaces w WHERE w.id = $1`, id))
}

func (s *Store) GetWorkspaceBySlug(ctx context.Context, slug string) (domain.Workspace, error) {
	return scanWorkspace(s.pool.QueryRow(ctx, `SELECT `+workspaceCols+` FROM workspaces w WHERE w.slug = $1`, slug))
}

func (s *Store) RenameWorkspace(ctx context.Context, id, name string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE workspaces SET name = $2 WHERE id = $1`, id, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListWorkspacesForUser returns every workspace the user belongs to, with
// their role, oldest membership first.
func (s *Store) ListWorkspacesForUser(ctx context.Context, userID string) ([]domain.WorkspaceWithRole, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+workspaceCols+`, m.role FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.user_id = $1 ORDER BY m.joined_at, w.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.WorkspaceWithRole{}
	for rows.Next() {
		var w domain.WorkspaceWithRole
		if err := rows.Scan(&w.ID, &w.Slug, &w.Name, &w.CreatedBy, &w.CreatedAt, &w.ScanVulnerabilities, &w.ScanSecrets, &w.Role); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// WorkspaceSummary is a workspace as the operator page lists it.
type WorkspaceSummary struct {
	domain.Workspace
	Members int
	Apps    int
}

// ListWorkspaces returns every workspace with member and app counts.
func (s *Store) ListWorkspaces(ctx context.Context) ([]WorkspaceSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+workspaceCols+`,
		(SELECT count(*) FROM memberships m WHERE m.workspace_id = w.id),
		(SELECT count(*) FROM apps a WHERE a.workspace_id = w.id)
		FROM workspaces w ORDER BY w.created_at, w.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceSummary{}
	for rows.Next() {
		var w WorkspaceSummary
		if err := rows.Scan(&w.ID, &w.Slug, &w.Name, &w.CreatedBy, &w.CreatedAt, &w.ScanVulnerabilities, &w.ScanSecrets, &w.Members, &w.Apps); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetMembership returns the user's role in a workspace, or ErrNotFound.
func (s *Store) GetMembership(ctx context.Context, workspaceID, userID string) (domain.Membership, error) {
	var m domain.Membership
	err := s.pool.QueryRow(ctx, `SELECT workspace_id, user_id, role, joined_at FROM memberships WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID).
		Scan(&m.WorkspaceID, &m.UserID, &m.Role, &m.JoinedAt)
	return m, wrapNotFound(err)
}

func (s *Store) ListMembers(ctx context.Context, workspaceID string) ([]domain.Member, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.workspace_id, m.user_id, m.role, m.joined_at, u.login, u.email, u.name, u.avatar_url
		FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.workspace_id = $1 ORDER BY m.joined_at, u.email`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Member{}
	for rows.Next() {
		var m domain.Member
		if err := rows.Scan(&m.WorkspaceID, &m.UserID, &m.Role, &m.JoinedAt, &m.Login, &m.Email, &m.Name, &m.AvatarURL); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMember inserts a membership, or updates the role of an existing one.
func (s *Store) AddMember(ctx context.Context, workspaceID, userID string, role domain.WorkspaceRole) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, $3)
		ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, workspaceID, userID, role)
	return err
}

func (s *Store) SetMemberRole(ctx context.Context, workspaceID, userID string, role domain.WorkspaceRole) error {
	tag, err := s.pool.Exec(ctx, `UPDATE memberships SET role = $3 WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID, role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveMember deletes the membership and, when it was the user's current
// workspace, points them at another one they belong to (or none). If the
// member was the workspace's last owner, the longest-standing admin (else
// the longest-standing member) becomes owner, so a workspace is never left
// without one; the promotion is returned for the caller to audit.
func (s *Store) RemoveMember(ctx context.Context, workspaceID, userID string) (OwnerPromotion, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return OwnerPromotion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM memberships WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID)
	if err != nil {
		return OwnerPromotion{}, err
	}
	if tag.RowsAffected() == 0 {
		return OwnerPromotion{}, ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET current_workspace_id = (SELECT workspace_id FROM memberships WHERE user_id = $1 ORDER BY joined_at LIMIT 1)
		WHERE id = $1 AND current_workspace_id = $2`, userID, workspaceID); err != nil {
		return OwnerPromotion{}, err
	}
	p, err := promoteOwner(ctx, tx, workspaceID)
	if err != nil {
		return OwnerPromotion{}, err
	}
	return p, tx.Commit(ctx)
}

// CountMembers is how many people are in a workspace.
func (s *Store) CountMembers(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE workspace_id = $1`, workspaceID).Scan(&n)
	return n, err
}

// CountOwners is how many owners a workspace has; it must never reach zero.
func (s *Store) CountOwners(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE workspace_id = $1 AND role = 'owner'`, workspaceID).Scan(&n)
	return n, err
}
