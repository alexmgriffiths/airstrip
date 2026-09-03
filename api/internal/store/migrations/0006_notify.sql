-- Per-app opt-out from the sandbox-wide Slack deploy notifications.
ALTER TABLE apps ADD COLUMN notify BOOLEAN NOT NULL DEFAULT true;
