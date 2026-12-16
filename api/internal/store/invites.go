package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"airstrip/api/internal/domain"
)

// ErrInviteUsed means the invitation was accepted or has expired.
var ErrInviteUsed = errors.New("this invitation is no longer valid")

// NewInviteToken returns a fresh one-time token and its stored hash.
func NewInviteToken() (token, hash string) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashInviteToken(token)
}

// HashInviteToken is what the invites table stores for a token.
func HashInviteToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const inviteCols = `id, workspace_id, email, role, invited_by, created_at, expires_at, accepted_at`

func scanInvite(row interface{ Scan(...any) error }) (domain.Invite, error) {
	var i domain.Invite
	err := row.Scan(&i.ID, &i.WorkspaceID, &i.Email, &i.Role, &i.InvitedBy, &i.CreatedAt, &i.ExpiresAt, &i.AcceptedAt)
	return i, wrapNotFound(err)
}

// CreateInvite stores the invitation; tokenHash is HashInviteToken(token).
func (s *Store) CreateInvite(ctx context.Context, inv *domain.Invite, tokenHash string) error {
	if inv.ID == "" {
		inv.ID = NewID()
	}
	inv.Email = strings.ToLower(strings.TrimSpace(inv.Email))
	if inv.ExpiresAt.IsZero() {
		inv.ExpiresAt = time.Now().Add(domain.InviteTTL)
	}
	row := s.pool.QueryRow(ctx, `INSERT INTO invites (id, workspace_id, email, role, token_hash, invited_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+inviteCols,
		inv.ID, inv.WorkspaceID, inv.Email, inv.Role, tokenHash, inv.InvitedBy, inv.ExpiresAt)
	created, err := scanInvite(row)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrConflict
		}
		return err
	}
	*inv = created
	return nil
}

// GetInviteByToken finds the invitation for a token, whatever its state.
func (s *Store) GetInviteByToken(ctx context.Context, token string) (domain.Invite, error) {
	return scanInvite(s.pool.QueryRow(ctx, `SELECT `+inviteCols+` FROM invites WHERE token_hash = $1`, HashInviteToken(token)))
}

// ListInvites returns a workspace's open invitations: not accepted, not expired.
func (s *Store) ListInvites(ctx context.Context, workspaceID string) ([]domain.Invite, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+inviteCols+` FROM invites
		WHERE workspace_id = $1 AND accepted_at IS NULL AND expires_at > now() ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Invite{}
	for rows.Next() {
		i, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) DeleteInvite(ctx context.Context, workspaceID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM invites WHERE workspace_id = $1 AND id = $2`, workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AcceptInvite marks the invitation accepted and adds the user to the
// workspace with the invited role, in one transaction. ErrInviteUsed when it
// was already accepted or has expired. A user who is already a member keeps
// the higher of their current role and the invited one.
func (s *Store) AcceptInvite(ctx context.Context, inviteID, userID string) (domain.Membership, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Membership{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	inv, err := scanInvite(tx.QueryRow(ctx, `SELECT `+inviteCols+` FROM invites WHERE id = $1 FOR UPDATE`, inviteID))
	if err != nil {
		return domain.Membership{}, err
	}
	if inv.AcceptedAt != nil || inv.Expired(time.Now()) {
		return domain.Membership{}, ErrInviteUsed
	}
	if _, err := tx.Exec(ctx, `UPDATE invites SET accepted_at = now() WHERE id = $1`, inviteID); err != nil {
		return domain.Membership{}, err
	}
	role := inv.Role
	if cur, err := scanMembership(tx.QueryRow(ctx, `SELECT workspace_id, user_id, role, joined_at FROM memberships WHERE workspace_id = $1 AND user_id = $2`, inv.WorkspaceID, userID)); err == nil {
		if roleRank(cur.Role) > roleRank(role) {
			role = cur.Role
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, $3)
		ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, inv.WorkspaceID, userID, role); err != nil {
		return domain.Membership{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET current_workspace_id = $2 WHERE id = $1`, userID, inv.WorkspaceID); err != nil {
		return domain.Membership{}, err
	}
	m, err := scanMembership(tx.QueryRow(ctx, `SELECT workspace_id, user_id, role, joined_at FROM memberships WHERE workspace_id = $1 AND user_id = $2`, inv.WorkspaceID, userID))
	if err != nil {
		return domain.Membership{}, err
	}
	return m, tx.Commit(ctx)
}

func scanMembership(row interface{ Scan(...any) error }) (domain.Membership, error) {
	var m domain.Membership
	err := row.Scan(&m.WorkspaceID, &m.UserID, &m.Role, &m.JoinedAt)
	return m, wrapNotFound(err)
}

func roleRank(r domain.WorkspaceRole) int {
	switch r {
	case domain.RoleOwner:
		return 3
	case domain.RoleAdmin:
		return 2
	case domain.RoleMember:
		return 1
	}
	return 0
}
