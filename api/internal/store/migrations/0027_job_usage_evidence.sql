-- Billing ownership must outlive the app. Reserve infrastructure slugs forever
-- so delayed provider evidence can never be assigned to a different customer.
CREATE TABLE usage_app_inventory (
 app_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, slug TEXT NOT NULL UNIQUE,
 created_at TIMESTAMPTZ NOT NULL, deleted_at TIMESTAMPTZ
);
INSERT INTO usage_app_inventory(app_id,workspace_id,slug,created_at)
 SELECT id,workspace_id,slug,created_at FROM apps;
CREATE FUNCTION remember_usage_app() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  UPDATE usage_app_inventory SET deleted_at=clock_timestamp() WHERE app_id=OLD.id;
  RETURN OLD;
 END IF;
 IF TG_OP='UPDATE' THEN
  IF (NEW.id,NEW.workspace_id,NEW.slug) IS DISTINCT FROM (OLD.id,OLD.workspace_id,OLD.slug) THEN
   RAISE EXCEPTION 'billing resource ownership is immutable';
  END IF;
 ELSE
  INSERT INTO usage_app_inventory(app_id,workspace_id,slug,created_at)
   VALUES(NEW.id,NEW.workspace_id,NEW.slug,NEW.created_at);
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER remember_usage_app AFTER INSERT OR UPDATE OR DELETE ON apps
 FOR EACH ROW EXECUTE FUNCTION remember_usage_app();

-- Sanitized provider evidence only: ECS events can contain environment values.
-- No foreign keys to deletable app/workspace records.
CREATE TABLE job_usage_evidence (
 task_arn TEXT PRIMARY KEY, app_id TEXT NOT NULL, workspace_id TEXT NOT NULL,
 evidence JSONB NOT NULL, recorded_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
