-- Custom domains: a hostname of the customer's own that routes to an app.
-- Each one gets its own ACM certificate (DNS-validated by the customer) that
-- is attached to the shared HTTPS listener once issued; the app's listener
-- rule then matches the domain alongside its platform address.
--
-- status: pending (certificate not requested yet) → issuing (waiting for the
-- validation CNAME) → active (attached and routed) | failed (message says why).

CREATE TABLE app_domains (
    app_id           TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    domain           TEXT NOT NULL UNIQUE CHECK (domain = lower(domain) AND domain <> ''),
    status           TEXT NOT NULL CHECK (status IN ('pending', 'issuing', 'active', 'failed')),
    certificate_arn  TEXT NOT NULL DEFAULT '',
    validation_name  TEXT NOT NULL DEFAULT '',
    validation_value TEXT NOT NULL DEFAULT '',
    message          TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    activated_at     TIMESTAMPTZ NULL,
    PRIMARY KEY (app_id, domain)
);

CREATE INDEX app_domains_status_idx ON app_domains(status) WHERE status IN ('pending', 'issuing');
