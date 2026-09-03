-- What the security scan found for each deployment, read back from the
-- build log, so the UI can explain a blocked build in plain words.
ALTER TABLE deployments ADD COLUMN scan_findings JSONB;

-- Vulnerability ids an admin has decided do not block builds, on any app.
-- Passed to every build as TRIVY_ALLOW. Secrets can never be allowed.
CREATE TABLE scan_allowlist (
    id          TEXT PRIMARY KEY CHECK (id <> ''),
    note        TEXT NOT NULL DEFAULT '',
    added_by    TEXT NOT NULL,
    added_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
