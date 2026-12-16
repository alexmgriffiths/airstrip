CREATE TABLE usage_runtime_inventory (
 app_id TEXT NOT NULL,generation TEXT NOT NULL,snapshot JSONB NOT NULL,
 started_at TIMESTAMPTZ NOT NULL DEFAULT now(),ended_at TIMESTAMPTZ,PRIMARY KEY(app_id,generation)
);
INSERT INTO usage_runtime_inventory(app_id,generation,snapshot,started_at)
 SELECT id,resource_generation,jsonb_build_object('ID',id,'WorkspaceID',workspace_id,'Slug',slug,'Runtime',runtime,'Tier',tier,'MemoryMB',memory_mb,'Framework',framework,'HasStorage',has_storage,'CreatedAt',created_at,'resourceGeneration',resource_generation),created_at FROM apps;

CREATE TABLE usage_domain_history (
 id BIGSERIAL PRIMARY KEY,app_id TEXT NOT NULL,hostname TEXT NOT NULL,
 started_at TIMESTAMPTZ NOT NULL,ended_at TIMESTAMPTZ
);
INSERT INTO usage_domain_history(app_id,hostname,started_at) SELECT app_id,domain,created_at FROM app_domains;
CREATE FUNCTION remember_usage_domain() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN UPDATE usage_domain_history SET ended_at=clock_timestamp() WHERE app_id=OLD.app_id AND hostname=OLD.domain AND ended_at IS NULL;RETURN OLD; END IF;
 INSERT INTO usage_domain_history(app_id,hostname,started_at) VALUES(NEW.app_id,NEW.domain,NEW.created_at);RETURN NEW;
END $$;
CREATE TRIGGER remember_usage_domain AFTER INSERT OR DELETE ON app_domains FOR EACH ROW EXECUTE FUNCTION remember_usage_domain();

CREATE TABLE usage_build_inventory(build_id TEXT PRIMARY KEY,app_id TEXT NOT NULL,workspace_id TEXT NOT NULL,started_at TIMESTAMPTZ NOT NULL);
INSERT INTO usage_build_inventory SELECT d.build_id,d.app_id,a.workspace_id,d.started_at FROM deployments d JOIN apps a ON a.id=d.app_id WHERE d.build_id<>'' ON CONFLICT DO NOTHING;
CREATE FUNCTION remember_usage_build() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.build_id<>'' THEN INSERT INTO usage_build_inventory SELECT NEW.build_id,NEW.app_id,workspace_id,NEW.started_at FROM apps WHERE id=NEW.app_id ON CONFLICT DO NOTHING; END IF;RETURN NEW;
END $$;
CREATE TRIGGER remember_usage_build AFTER INSERT OR UPDATE ON deployments FOR EACH ROW EXECUTE FUNCTION remember_usage_build();
