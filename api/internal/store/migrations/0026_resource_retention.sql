CREATE TABLE edge_route_keys (
 key TEXT PRIMARY KEY, app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
 value TEXT NOT NULL, object_key TEXT NOT NULL DEFAULT '', owners TEXT[] NOT NULL DEFAULT '{}',
 last_seen TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX edge_route_keys_retention ON edge_route_keys(last_seen);
