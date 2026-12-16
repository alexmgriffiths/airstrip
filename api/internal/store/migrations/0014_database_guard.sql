-- The database guard: where each app's database stands with the instance
-- (ok, notice, cooldown, suspended), whether it is read-only at its storage
-- cap, and its last measured size. apps.id is TEXT, so app_id is too.
ALTER TABLE apps
    ADD COLUMN db_state        TEXT NOT NULL DEFAULT 'ok' CHECK (db_state IN ('ok', 'notice', 'cooldown', 'suspended')),
    ADD COLUMN db_state_until  TIMESTAMPTZ NULL,
    ADD COLUMN db_state_reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN db_read_only    BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN db_size_bytes   BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN db_measured_at  TIMESTAMPTZ NULL;

-- One row per rung the guard climbed for an app; the escalation rules
-- ("third notice in an hour") count these. Pruned after seven days.
CREATE TABLE db_incidents (
    id      BIGSERIAL PRIMARY KEY,
    app_id  TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    kind    TEXT NOT NULL,
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    detail  JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX db_incidents_app_at_idx ON db_incidents(app_id, at);
