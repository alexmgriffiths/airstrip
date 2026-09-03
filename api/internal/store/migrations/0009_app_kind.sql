-- Two kinds of app. A "web" app is always on behind the shared ALB. A "job"
-- app has no address and no always-on task: its start command runs on a
-- schedule (kept as the app's "run" job in cron_jobs), then exits.
ALTER TABLE apps ADD COLUMN kind TEXT NOT NULL DEFAULT 'web' CHECK (kind IN ('web', 'job'));
