-- The per-workspace repository gate was an internal control from the days
-- when Airstrip ran one org's deployments. Which repositories are deployable
-- is now decided by what the customer selects when installing the GitHub
-- App, so the table and the request/dismissal trail it produced both go.
DROP TABLE IF EXISTS repo_allowlist;

DELETE FROM audit_log WHERE action IN ('allowlist.add', 'allowlist.remove', 'allowlist.request', 'allowlist.dismiss', 'deploy.blocked');
