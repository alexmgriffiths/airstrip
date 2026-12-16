package store

// GitHub App installations: which installations exist, which workspace each
// belongs to, and the two queries the deploy path needs (which apps use an
// installation, and which apps a push from one installation reaches).

import (
	"context"
	"time"

	"airstrip/api/internal/domain"
)

const installationCols = `i.id, coalesce(i.workspace_id, ''), i.account_login, i.account_type, i.account_id, i.installed_at, i.suspended`

func scanInstallation(row interface{ Scan(...any) error }) (domain.GitHubInstallation, error) {
	var in domain.GitHubInstallation
	err := row.Scan(&in.ID, &in.WorkspaceID, &in.AccountLogin, &in.AccountType, &in.AccountID, &in.InstalledAt, &in.Suspended)
	return in, wrapNotFound(err)
}

// UpsertInstallation records an installation. The workspace is set only
// when the caller knows it (non-empty): the setup callback and the
// installation webhook can arrive in either order, and neither may undo
// what the other attached. Account details overwrite what is stored unless
// they are empty, so a bare "id + workspace" upsert keeps what a webhook
// already filled in.
func (s *Store) UpsertInstallation(ctx context.Context, in domain.GitHubInstallation) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO github_installations (id, workspace_id, account_login, account_type, account_id, installed_at, suspended)
		VALUES ($1, nullif($2, ''), $3, $4, $5, coalesce($6, now()), $7)
		ON CONFLICT (id) DO UPDATE SET
			workspace_id  = coalesce(EXCLUDED.workspace_id, github_installations.workspace_id),
			account_login = CASE WHEN EXCLUDED.account_login = '' THEN github_installations.account_login ELSE EXCLUDED.account_login END,
			account_type  = CASE WHEN EXCLUDED.account_login = '' THEN github_installations.account_type ELSE EXCLUDED.account_type END,
			account_id    = CASE WHEN EXCLUDED.account_id = 0 THEN github_installations.account_id ELSE EXCLUDED.account_id END,
			suspended     = EXCLUDED.suspended`,
		in.ID, in.WorkspaceID, in.AccountLogin, domain.NormalizeGitHubAccountType(in.AccountType), in.AccountID, nullTime(in.InstalledAt), in.Suspended)
	return err
}

func (s *Store) GetInstallation(ctx context.Context, id int64) (domain.GitHubInstallation, error) {
	return scanInstallation(s.pool.QueryRow(ctx, `SELECT `+installationCols+` FROM github_installations i WHERE i.id = $1`, id))
}

// ListWorkspaceInstallations returns one workspace's installations, oldest
// first, suspended ones included (callers decide what to do with them).
func (s *Store) ListWorkspaceInstallations(ctx context.Context, workspaceID string) ([]domain.GitHubInstallation, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+installationCols+` FROM github_installations i WHERE i.workspace_id = $1 ORDER BY i.installed_at, i.id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.GitHubInstallation
	for rows.Next() {
		in, err := scanInstallation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// ListUnattachedInstallations returns the installations no workspace has
// claimed, oldest first. They are what the workspace GitHub page offers to
// whoever administers the GitHub account they sit on.
func (s *Store) ListUnattachedInstallations(ctx context.Context) ([]domain.GitHubInstallation, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+installationCols+` FROM github_installations i
		WHERE i.workspace_id IS NULL AND NOT i.suspended ORDER BY i.installed_at, i.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.GitHubInstallation
	for rows.Next() {
		in, err := scanInstallation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// InstallationSummary is an installation with the name of its workspace,
// for the operator view.
type InstallationSummary struct {
	domain.GitHubInstallation
	WorkspaceName string
}

// ListInstallations returns every installation, attached or not, oldest first.
func (s *Store) ListInstallations(ctx context.Context) ([]InstallationSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+installationCols+`, coalesce(w.name, '')
		FROM github_installations i LEFT JOIN workspaces w ON w.id = i.workspace_id
		ORDER BY i.installed_at, i.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstallationSummary
	for rows.Next() {
		var in InstallationSummary
		if err := rows.Scan(&in.ID, &in.WorkspaceID, &in.AccountLogin, &in.AccountType, &in.AccountID, &in.InstalledAt, &in.Suspended, &in.WorkspaceName); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// SetInstallationWorkspace attaches an installation to a workspace, or
// detaches it when workspaceID is empty.
func (s *Store) SetInstallationWorkspace(ctx context.Context, id int64, workspaceID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE github_installations SET workspace_id = nullif($2, '') WHERE id = $1`, id, workspaceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetInstallationSuspended(ctx context.Context, id int64, suspended bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE github_installations SET suspended = $2 WHERE id = $1`, id, suspended)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteInstallation removes an uninstalled installation. Apps that used it
// forget it (installation_id NULL) so a later installation can be adopted.
func (s *Store) DeleteInstallation(ctx context.Context, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE apps SET installation_id = NULL WHERE installation_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM github_installations WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetAppInstallation records which installation an app's repository is
// reached through.
func (s *Store) SetAppInstallation(ctx context.Context, appID string, installationID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE apps SET installation_id = nullif($2, 0), updated_at = now() WHERE id = $1`, appID, installationID)
	return err
}

// ListAppsUsingInstallation returns the apps in a workspace that deploy
// through an installation, by name.
func (s *Store) ListAppsUsingInstallation(ctx context.Context, workspaceID string, installationID int64) ([]domain.App, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+appCols+appFrom+`WHERE a.workspace_id = $1 AND a.installation_id = $2 ORDER BY a.name`, workspaceID, installationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectApps(rows)
}

// ListAppsForPush returns the apps a push from one installation deploys:
// those backed by the repository that use that installation, plus those
// that do not know their installation yet but live in a workspace the
// installation is attached to. An app in another workspace that happens
// to be backed by the same repository through its own installation is not
// touched.
func (s *Store) ListAppsForPush(ctx context.Context, repoID, installationID int64) ([]domain.App, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+appCols+appFrom+`
		WHERE a.repo_id = $1
		  AND (a.installation_id = $2
		       OR (a.installation_id IS NULL AND a.workspace_id IN (SELECT workspace_id FROM github_installations WHERE id = $2)))
		ORDER BY a.created_at`, repoID, installationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectApps(rows)
}

// AdoptInstallations gives every app that does not know its installation
// the one installation attached to its workspace, when there is exactly
// one. Returns how many apps changed. Safe to run on every boot.
func (s *Store) AdoptInstallations(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE apps a SET installation_id = one.id
		FROM (SELECT workspace_id, min(id) AS id FROM github_installations
		      WHERE workspace_id IS NOT NULL GROUP BY workspace_id HAVING count(*) = 1) one
		WHERE a.installation_id IS NULL AND a.workspace_id = one.workspace_id`)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// nullTime maps the zero time to NULL so a column default applies.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
