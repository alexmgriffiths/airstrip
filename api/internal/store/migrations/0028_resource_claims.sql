CREATE TABLE resource_claims (
 id TEXT PRIMARY KEY, app_id TEXT NOT NULL, workspace_id TEXT NOT NULL,
 deployment_id TEXT NOT NULL, region TEXT NOT NULL, kind TEXT NOT NULL,
 name TEXT NOT NULL, units JSONB NOT NULL,
 state TEXT NOT NULL DEFAULT 'planned' CHECK(state IN ('planned','active','deleting','released')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 last_error TEXT NOT NULL DEFAULT '',
 UNIQUE(region,kind,name)
);
CREATE INDEX resource_claims_owner ON resource_claims(app_id,state);
CREATE INDEX resource_claims_reconcile ON resource_claims(state,updated_at);

ALTER TABLE apps ADD COLUMN resource_generation TEXT NOT NULL DEFAULT '';
CREATE TABLE candidate_listener_priorities(id TEXT PRIMARY KEY, priority INTEGER NOT NULL UNIQUE CHECK(priority BETWEEN 100 AND 50000));

CREATE TABLE resource_discoveries (
 region TEXT NOT NULL, name TEXT NOT NULL, tags JSONB NOT NULL,
 first_seen TIMESTAMPTZ NOT NULL DEFAULT now(), last_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
 disposition TEXT NOT NULL DEFAULT 'quarantined', PRIMARY KEY(region,name)
);
