-- Limits scale with the app's tier, not with constants in the code. The
-- standard tier keeps the numbers every app had until now (1024 CPU units,
-- 2048 MiB, 2 replicas); the reliable tier runs larger tasks, so the row
-- checks widen to the largest tier and the code holds each app to its own.
--
-- Workspace deletion also lands here: a workspace's rows go with it, so the
-- owner can close it without us. Memberships, invites, billing and metered
-- usage already cascade; the workspace's installations detach (SET NULL) at
-- the database level and the delete removes them explicitly, so an account
-- that never had a workspace is not left owning GitHub rows.

ALTER TABLE apps
    DROP CONSTRAINT IF EXISTS apps_cpu_check,
    DROP CONSTRAINT IF EXISTS apps_memory_mb_check,
    DROP CONSTRAINT IF EXISTS apps_replicas_check;

ALTER TABLE apps
    ADD CONSTRAINT apps_cpu_check CHECK (cpu IN (256, 512, 1024, 2048)),
    ADD CONSTRAINT apps_memory_mb_check CHECK (memory_mb BETWEEN 512 AND 4096),
    ADD CONSTRAINT apps_replicas_check CHECK (replicas BETWEEN 0 AND 4);

-- The workspace an app belongs to is gone only once its apps are, so the
-- reference stays strict; everything a workspace owns on its own goes with
-- it.
ALTER TABLE audit_log DROP CONSTRAINT IF EXISTS audit_log_workspace_id_fkey;
