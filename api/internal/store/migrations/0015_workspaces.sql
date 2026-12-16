-- Workspaces: the customer boundary. Every app, allowlist rule and audit row
-- belongs to one workspace; users belong to workspaces through memberships
-- with a role. Platform operators (users.operator) see across workspaces.

CREATE TABLE workspaces (
    id          TEXT PRIMARY KEY,
    slug        TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$' OR slug ~ '^[a-z0-9]$'),
    name        TEXT NOT NULL CHECK (name <> ''),
    created_by  TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE memberships (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role         TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    joined_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);

CREATE INDEX memberships_user_idx ON memberships(user_id);

-- One-time invitation links. Only the token's hash is stored; the token is
-- shown once, at creation.
CREATE TABLE invites (
    id           TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    email        TEXT NOT NULL CHECK (email <> ''),
    role         TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    token_hash   TEXT NOT NULL UNIQUE,
    invited_by   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    accepted_at  TIMESTAMPTZ NULL
);

CREATE INDEX invites_workspace_idx ON invites(workspace_id, created_at DESC);

-- Users sign in with GitHub. Roles live on memberships now; the operator
-- flag is the one platform-level right.
ALTER TABLE users
    ADD COLUMN operator             BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN github_id            BIGINT UNIQUE NULL,
    ADD COLUMN login                TEXT NOT NULL DEFAULT '',
    ADD COLUMN avatar_url           TEXT NOT NULL DEFAULT '',
    ADD COLUMN current_workspace_id TEXT NULL REFERENCES workspaces(id) ON DELETE SET NULL;

-- Apps: the slug is the infrastructure name (hostname label, stack, ECR
-- repository, SSM prefix, bucket, log group, database); the name is what
-- people see, unique per workspace.
ALTER TABLE apps
    ADD COLUMN workspace_id TEXT NULL REFERENCES workspaces(id),
    ADD COLUMN slug         TEXT NULL;

ALTER TABLE repo_allowlist ADD COLUMN workspace_id TEXT NULL REFERENCES workspaces(id) ON DELETE CASCADE;
ALTER TABLE audit_log ADD COLUMN workspace_id TEXT NULL;

-- Backfill: everything that exists today moves into one "default" workspace.
-- Admins own it (the first admin as owner, the rest as admins), members are
-- members, and every admin becomes a platform operator.
DO $$
DECLARE
    ws_id TEXT;
    first_admin TEXT;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM users) THEN
        RETURN;
    END IF;
    ws_id := replace(gen_random_uuid()::text, '-', '');
    SELECT id INTO first_admin FROM users WHERE role = 'admin' ORDER BY created_at, id LIMIT 1;
    IF first_admin IS NULL THEN
        SELECT id INTO first_admin FROM users ORDER BY created_at, id LIMIT 1;
    END IF;
    INSERT INTO workspaces (id, slug, name, created_by) VALUES (ws_id, 'default', 'Default', first_admin);
    INSERT INTO memberships (workspace_id, user_id, role, joined_at)
        SELECT ws_id, id,
               CASE WHEN id = first_admin THEN 'owner' WHEN role = 'admin' THEN 'admin' ELSE 'member' END,
               created_at
        FROM users;
    UPDATE users SET operator = true WHERE role = 'admin';
    UPDATE users SET current_workspace_id = ws_id;
    UPDATE apps SET workspace_id = ws_id, slug = name;
    UPDATE repo_allowlist SET workspace_id = ws_id;
    UPDATE audit_log SET workspace_id = ws_id;
END $$;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
ALTER TABLE users DROP COLUMN role;

ALTER TABLE apps
    ALTER COLUMN workspace_id SET NOT NULL,
    ALTER COLUMN slug SET NOT NULL,
    ADD CONSTRAINT apps_slug_check CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$'),
    ADD CONSTRAINT apps_slug_key UNIQUE (slug),
    DROP CONSTRAINT apps_name_key,
    ADD CONSTRAINT apps_workspace_name_key UNIQUE (workspace_id, name);

DROP INDEX apps_repo_id_idx;
CREATE UNIQUE INDEX apps_workspace_repo_idx ON apps(workspace_id, repo_id);

ALTER TABLE repo_allowlist
    ALTER COLUMN workspace_id SET NOT NULL,
    DROP CONSTRAINT repo_allowlist_pkey,
    ADD PRIMARY KEY (workspace_id, pattern);

CREATE INDEX audit_log_workspace_idx ON audit_log(workspace_id, at DESC);
