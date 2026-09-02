-- Opt-in private S3 bucket per app. retention_days 0 = keep forever.
ALTER TABLE apps ADD COLUMN has_storage BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE apps ADD COLUMN storage_retention_days INTEGER NOT NULL DEFAULT 90 CHECK (storage_retention_days >= 0);
