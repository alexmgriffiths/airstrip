-- Which repositories may be deployed. The GitHub App is installed on the
-- whole org so new repositories appear automatically; this table is the
-- platform-side gate. Patterns are matched against the repository name
-- (without the org) with shell-style globs, case-insensitively.
CREATE TABLE repo_allowlist (
    pattern     TEXT PRIMARY KEY CHECK (pattern <> ''),
    note        TEXT NOT NULL DEFAULT '',
    added_by    TEXT NOT NULL,
    added_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
