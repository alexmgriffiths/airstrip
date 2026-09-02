-- Opt-in Redis sidecar per app (localhost:6379 inside the task, nothing shared).
ALTER TABLE apps ADD COLUMN has_cache BOOLEAN NOT NULL DEFAULT false;
