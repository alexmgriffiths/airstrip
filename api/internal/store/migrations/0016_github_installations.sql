-- GitHub App installations, one row per installation of the platform's App
-- on a GitHub organization or user account. Each is attached to at most one
-- workspace; the workspace's admins install the App from the Workspace page
-- and the setup URL (or the installation webhook) records it here. A row
-- with no workspace is one the webhook saw first (or whose workspace was
-- deleted); operators attach those.

CREATE TABLE github_installations (
    id            BIGINT PRIMARY KEY,   -- GitHub's installation id
    workspace_id  TEXT NULL REFERENCES workspaces(id) ON DELETE SET NULL,
    account_login TEXT NOT NULL DEFAULT '',
    account_type  TEXT NOT NULL DEFAULT 'Organization' CHECK (account_type IN ('Organization', 'User')),
    account_id    BIGINT NOT NULL DEFAULT 0,
    installed_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    suspended     BOOLEAN NOT NULL DEFAULT false
);

CREATE INDEX github_installations_workspace_idx ON github_installations(workspace_id);

-- Apps remember which installation grants access to their repository. NULL
-- means unknown: the app adopts its workspace's installation on boot when
-- there is exactly one, and a push from the installation fills it in.
ALTER TABLE apps ALTER COLUMN installation_id DROP NOT NULL;
UPDATE apps SET installation_id = NULL WHERE installation_id = 0;

-- Backfill: the single installation every app used so far becomes a row,
-- attached to a workspace when only one workspace used it (the account
-- details arrive with the next webhook or boot refresh); otherwise it is
-- left for an operator to attach.
INSERT INTO github_installations (id, workspace_id)
SELECT installation_id,
       CASE WHEN count(DISTINCT workspace_id) = 1 THEN min(workspace_id) ELSE NULL END
FROM apps
WHERE installation_id IS NOT NULL
GROUP BY installation_id;
