-- Scheduled jobs: a command run inside the app's own image on a schedule
-- (EventBridge Scheduler -> ECS RunTask, rendered into the app's stack), and
-- the runs the control plane's watcher records for them.
CREATE TABLE cron_jobs (
    id              TEXT PRIMARY KEY,
    app_id          TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    name            TEXT NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,19}$'),
    schedule        TEXT NOT NULL,
    schedule_expr   TEXT NOT NULL,
    schedule_text   TEXT NOT NULL,
    command         TEXT NOT NULL,
    timeout_minutes INTEGER NOT NULL DEFAULT 60 CHECK (timeout_minutes BETWEEN 1 AND 360),
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_by      TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (app_id, name)
);

CREATE TABLE cron_runs (
    task_arn     TEXT PRIMARY KEY,
    app_id       TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    job_name     TEXT NOT NULL,
    trigger      TEXT NOT NULL DEFAULT 'schedule',
    triggered_by TEXT NOT NULL DEFAULT 'scheduler',
    status       TEXT NOT NULL,
    exit_code    INTEGER,
    reason       TEXT NOT NULL DEFAULT '',
    started_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    stopped_at   TIMESTAMPTZ
);

CREATE INDEX cron_runs_app_idx ON cron_runs(app_id, started_at DESC);
