ALTER TABLE deployments ADD COLUMN execution JSONB NOT NULL DEFAULT '{}';
-- Fail migration rather than silently discard an existing running deployment.
CREATE UNIQUE INDEX deployments_one_unfinished ON deployments(app_id) WHERE finished_at IS NULL;
ALTER TABLE usage_hours DROP CONSTRAINT usage_hours_pkey;
ALTER TABLE usage_hours ADD PRIMARY KEY (workspace_id, app_id, day, tier, cpu);
CREATE TABLE usage_intervals (
 workspace_id TEXT NOT NULL, app_id TEXT NOT NULL, interval_start TIMESTAMPTZ NOT NULL,
 PRIMARY KEY (workspace_id, app_id, interval_start)
);
