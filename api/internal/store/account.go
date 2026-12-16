package store

// Closing things down: deleting a workspace, closing an account, and the
// rule that keeps a workspace from ending up without an owner. All of it
// is the customer's to do; none of it goes through the operator.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"airstrip/api/internal/domain"
)

// ErrHasApps means a workspace still has apps, so it cannot be deleted.
var ErrOutstandingBilling = errors.New("settle outstanding usage and invoices before deleting this workspace")

var ErrHasApps = errors.New("the workspace still has apps")

// ErrSoleOwner means the user is the only owner of a workspace that has
// apps and nobody else to hand it to. Workspaces names the workspaces.
type ErrSoleOwner struct{ Workspaces []string }

func (e *ErrSoleOwner) Error() string {
	return "sole owner of a workspace with apps: " + join(e.Workspaces)
}

func join(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

// OwnerPromotion records that a workspace's last owner left and somebody
// else was made owner in their place, for the caller to audit.
type OwnerPromotion struct {
	WorkspaceID string
	UserID      string
	FromRole    domain.WorkspaceRole
}

// CountApps is how many apps a workspace has, deleting ones included.
func (s *Store) CountApps(ctx context.Context, workspaceID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM apps WHERE workspace_id = $1`, workspaceID).Scan(&n)
	return n, err
}

// DeleteWorkspace removes a workspace and everything that belongs to it:
// memberships, invitations, its billing row and metered usage (all by
// cascade) and its GitHub App installations. It refuses with ErrHasApps
// while the workspace still has apps, so nothing that costs money is ever
// deleted by surprise. Members whose current workspace it was are moved to
// another of theirs, or to none.
func (s *Store) DeleteWorkspace(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := deleteWorkspaceTx(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func deleteWorkspaceTx(ctx context.Context, tx pgx.Tx, id string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workspaces WHERE id = $1)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	var apps int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM apps WHERE workspace_id = $1`, id).Scan(&apps); err != nil {
		return err
	}
	if apps > 0 {
		return ErrHasApps
	}

	var debt bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_invoices WHERE workspace_id=$1 AND status NOT IN ('paid','void')) OR (EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=$1 AND stripe_customer_id<>'' AND NOT exempt) AND EXISTS(SELECT 1 FROM usage_events WHERE workspace_id=$1 AND invoice_id IS NULL AND billable AND quantity>0 AND occurred_at>=(SELECT starts_at FROM billing_collection_config WHERE singleton)))`, id).Scan(&debt); err != nil {
		return err
	}
	if debt {
		return ErrOutstandingBilling
	}
	members, err := memberIDs(ctx, tx, id)
	if err != nil {
		return err
	}
	// The installations the workspace attached are its own; a later install
	// makes a new row, and the operator route can still adopt a stray one.
	if _, err := tx.Exec(ctx, `DELETE FROM github_installations WHERE workspace_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspaces WHERE id = $1`, id); err != nil {
		return err
	}
	// current_workspace_id was set to NULL by the cascade; point everyone at
	// the oldest workspace they still belong to.
	if len(members) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE users u SET current_workspace_id =
			(SELECT m.workspace_id FROM memberships m WHERE m.user_id = u.id ORDER BY m.joined_at LIMIT 1)
			WHERE u.current_workspace_id IS NULL AND u.id = ANY($1)`, members); err != nil {
			return err
		}
	}
	return nil
}

func memberIDs(ctx context.Context, tx pgx.Tx, workspaceID string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT user_id FROM memberships WHERE workspace_id = $1`, workspaceID)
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

// promoteOwner makes somebody owner when a workspace has no owner left:
// the longest-standing admin, else the longest-standing member. It returns
// the zero promotion when the workspace still has an owner or has nobody
// left in it at all.
func promoteOwner(ctx context.Context, tx pgx.Tx, workspaceID string) (OwnerPromotion, error) {
	var owners int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE workspace_id = $1 AND role = 'owner'`, workspaceID).Scan(&owners); err != nil {
		return OwnerPromotion{}, err
	}
	if owners > 0 {
		return OwnerPromotion{}, nil
	}
	var userID string
	var role domain.WorkspaceRole
	err := tx.QueryRow(ctx, `SELECT user_id, role FROM memberships WHERE workspace_id = $1
		ORDER BY (role = 'admin') DESC, joined_at, user_id LIMIT 1`, workspaceID).Scan(&userID, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return OwnerPromotion{}, nil
	}
	if err != nil {
		return OwnerPromotion{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE memberships SET role = 'owner' WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID); err != nil {
		return OwnerPromotion{}, err
	}
	return OwnerPromotion{WorkspaceID: workspaceID, UserID: userID, FromRole: role}, nil
}

// DeleteUserResult is what closing an account did, for the audit trail.
type DeleteUserResult struct {
	// DeletedWorkspaces are the workspaces that went with the account: the
	// ones it owned alone, with no apps and nobody else in them.
	DeletedWorkspaces []string
	// Promotions are the workspaces whose last owner this was, and who
	// became owner instead.
	Promotions []OwnerPromotion
}

// DeleteUser closes an account. It refuses with *ErrSoleOwner when the user
// is the only owner of a workspace that has apps and has nobody else who
// could take it over: those apps have to be handed on or deleted first.
// Otherwise the memberships go, workspaces that were theirs alone and empty
// go with them, a workspace they were the last owner of gets a new owner,
// apps they own move to somebody who is still there, and the user row is
// deleted.
func (s *Store) DeleteUser(ctx context.Context, userID string) (DeleteUserResult, error) {
	var out DeleteUserResult
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Every workspace the user owns where nobody else does.
	rows, err := tx.Query(ctx, `SELECT w.id, w.name,
			(SELECT count(*) FROM apps a WHERE a.workspace_id = w.id),
			(SELECT count(*) FROM memberships m2 WHERE m2.workspace_id = w.id AND m2.user_id <> $1)
		FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
		WHERE m.user_id = $1 AND m.role = 'owner'
		  AND (SELECT count(*) FROM memberships o WHERE o.workspace_id = w.id AND o.role = 'owner') = 1
		ORDER BY w.name`, userID)
	if err != nil {
		return out, err
	}
	type soleOwned struct {
		id, name           string
		apps, otherMembers int
	}
	var owned []soleOwned
	for rows.Next() {
		var s soleOwned
		if err := rows.Scan(&s.id, &s.name, &s.apps, &s.otherMembers); err != nil {
			rows.Close()
			return out, err
		}
		owned = append(owned, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	var stuck []string
	for _, w := range owned {
		if w.apps > 0 && w.otherMembers == 0 {
			stuck = append(stuck, w.name)
		}
	}
	if len(stuck) > 0 {
		return out, &ErrSoleOwner{Workspaces: stuck}
	}

	for _, w := range owned {
		if w.otherMembers == 0 {
			if err := deleteWorkspaceTx(ctx, tx, w.id); err != nil {
				return out, err
			}
			out.DeletedWorkspaces = append(out.DeletedWorkspaces, w.name)
		}
	}

	// Apps this user owns elsewhere move to somebody still in the workspace
	// (an owner first, then an admin, then the longest-standing member), so
	// the app keeps a real owner on it.
	if _, err := tx.Exec(ctx, `UPDATE apps a SET owner_id = COALESCE(
			(SELECT m.user_id FROM memberships m WHERE m.workspace_id = a.workspace_id AND m.user_id <> $1
			 ORDER BY (m.role = 'owner') DESC, (m.role = 'admin') DESC, m.joined_at LIMIT 1), a.owner_id)
		WHERE a.owner_id = $1`, userID); err != nil {
		return out, err
	}

	// The memberships that are left, and a new owner wherever this was the
	// last one.
	remaining, err := userWorkspaces(ctx, tx, userID)
	if err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM memberships WHERE user_id = $1`, userID); err != nil {
		return out, err
	}
	for _, wsID := range remaining {
		p, err := promoteOwner(ctx, tx, wsID)
		if err != nil {
			return out, err
		}
		if p.UserID != "" {
			out.Promotions = append(out.Promotions, p)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

func userWorkspaces(ctx context.Context, tx pgx.Tx, userID string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT workspace_id FROM memberships WHERE user_id = $1`, userID)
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
