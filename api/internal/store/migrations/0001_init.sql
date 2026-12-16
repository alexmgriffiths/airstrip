-- Control plane schema. Lives in the "{platform}" database on the shared Postgres.
-- App databases are separate DATABASEs on the same instance, never tables here.

CREATE TABLE users (
    id          TEXT PRIMARY KEY,
    email       TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL DEFAULT '',
    role        TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'admin')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE apps (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$'),
    owner_id         TEXT NOT NULL REFERENCES users(id),
    repo_id          BIGINT NOT NULL,
    repo_full_name   TEXT NOT NULL,
    installation_id  BIGINT NOT NULL,
    default_branch   TEXT NOT NULL DEFAULT 'main',

    framework        TEXT NOT NULL DEFAULT 'unknown',
    builder          TEXT NOT NULL CHECK (builder IN ('dockerfile', 'buildpacks', 'static')),
    build_command    TEXT NOT NULL DEFAULT '',
    start_command    TEXT NOT NULL DEFAULT '',
    output_dir       TEXT NOT NULL DEFAULT '',
    port             INTEGER NOT NULL DEFAULT 8080 CHECK (port BETWEEN 1024 AND 65535),
    health_path      TEXT NOT NULL DEFAULT '/',
    root_dir         TEXT NOT NULL DEFAULT '',

    cpu              INTEGER NOT NULL DEFAULT 256 CHECK (cpu IN (256, 512, 1024)),
    memory_mb        INTEGER NOT NULL DEFAULT 512 CHECK (memory_mb BETWEEN 512 AND 2048),
    replicas         INTEGER NOT NULL DEFAULT 1 CHECK (replicas BETWEEN 0 AND 2),

    -- ALB listener rule priority; allocated once, unique for the platform.
    rule_priority    INTEGER NOT NULL UNIQUE,

    has_database     BOOLEAN NOT NULL DEFAULT false,
    status           TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'active', 'deleting')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX apps_repo_id_idx ON apps(repo_id);

CREATE TABLE deployments (
    id              TEXT PRIMARY KEY,
    app_id          TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    number          INTEGER NOT NULL,
    commit_sha      TEXT NOT NULL,
    commit_message  TEXT NOT NULL DEFAULT '',
    trigger         TEXT NOT NULL CHECK (trigger IN ('push', 'manual', 'rollback')),
    triggered_by    TEXT NOT NULL,

    build_id        TEXT NOT NULL DEFAULT '',
    build_status    TEXT NOT NULL DEFAULT 'pending',
    image_uri       TEXT NOT NULL DEFAULT '',
    scan_passed     BOOLEAN,

    rollout_status  TEXT NOT NULL DEFAULT 'pending',
    stack_event     TEXT NOT NULL DEFAULT '',
    superseded      BOOLEAN NOT NULL DEFAULT false,

    started_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at     TIMESTAMPTZ,
    UNIQUE (app_id, number)
);

CREATE INDEX deployments_app_started_idx ON deployments(app_id, started_at DESC);
CREATE INDEX deployments_active_idx ON deployments(finished_at) WHERE finished_at IS NULL;

-- Only the key and audit trail. Values live in SSM at
-- /{platform}/{stage}/apps/{app}/{key} as SecureString.
CREATE TABLE env_vars (
    app_id      TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    key         TEXT NOT NULL CHECK (key ~ '^[A-Z][A-Z0-9_]{0,63}$'),
    updated_by  TEXT NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, key)
);

-- Everything anyone does, for the infosec audit trail.
CREATE TABLE audit_log (
    id          BIGSERIAL PRIMARY KEY,
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_id    TEXT,
    actor_email TEXT NOT NULL,
    action      TEXT NOT NULL,
    app_id      TEXT,
    app_name    TEXT,
    detail      JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX audit_log_app_idx ON audit_log(app_id, at DESC);
CREATE INDEX audit_log_at_idx ON audit_log(at DESC);
