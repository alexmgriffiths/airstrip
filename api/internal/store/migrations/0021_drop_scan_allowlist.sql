-- The platform-wide vulnerability allow list was the operator deciding, for
-- every customer at once, that one vulnerability id does not block a build.
-- That is app-specific knowledge the platform operator does not have: a
-- workspace already sets its own scan policy (vulnerabilities warn by
-- default, secrets block by default) and a workspace admin can override one
-- blocked deployment. The table and the trail it produced both go.
DROP TABLE IF EXISTS scan_allowlist;

DELETE FROM audit_log WHERE action IN ('scan.allow', 'scan.unallow');
