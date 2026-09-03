-- A push that arrived while a rollout was in progress waits here and
-- deploys as soon as the rollout ends, instead of being dropped.
ALTER TABLE apps ADD COLUMN pending_sha TEXT NOT NULL DEFAULT '', ADD COLUMN pending_message TEXT NOT NULL DEFAULT '';
