-- Per-workspace security scan policy. Blocking a customer's deployment over
-- a transitive vulnerability is not viable on a multi-customer product, so
-- vulnerabilities are reported by default and secrets stop the deployment by
-- default; each workspace can set its own. Existing rows take the defaults.
ALTER TABLE workspaces
    ADD COLUMN scan_vulnerabilities TEXT NOT NULL DEFAULT 'warn'
        CHECK (scan_vulnerabilities IN ('warn', 'block')),
    ADD COLUMN scan_secrets TEXT NOT NULL DEFAULT 'block'
        CHECK (scan_secrets IN ('warn', 'block'));

-- Which class of finding stopped a deployment at the scan, so the override
-- offered on it does not depend on what the policy happens to be later.
ALTER TABLE deployments
    ADD COLUMN scan_blocked TEXT NOT NULL DEFAULT ''
        CHECK (scan_blocked IN ('', 'vulnerabilities', 'secrets')),
    -- Classes an admin demoted to 'warn' for this one build with an
    -- override, comma separated. Never a change to the workspace setting.
    ADD COLUMN scan_warn_only TEXT NOT NULL DEFAULT '';
