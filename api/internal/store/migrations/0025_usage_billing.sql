-- Accounting amounts are numeric micro-USD. Round once, when freezing an
-- invoice, never on each short meter tick. No historical usage is repriced.
CREATE TABLE billing_prices (
 metric TEXT PRIMARY KEY, micro_usd_per_unit NUMERIC NOT NULL CHECK(micro_usd_per_unit>=0),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE usage_events (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL,
 app_id TEXT NOT NULL, metric TEXT NOT NULL, occurred_at TIMESTAMPTZ NOT NULL,
 quantity NUMERIC NOT NULL CHECK(quantity>=0), micro_usd_per_unit NUMERIC NOT NULL CHECK(micro_usd_per_unit>=0),
 amount_micro_usd NUMERIC GENERATED ALWAYS AS (quantity*micro_usd_per_unit) STORED,
 billable BOOLEAN NOT NULL DEFAULT true, metadata JSONB NOT NULL DEFAULT '{}', created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX usage_events_workspace_period ON usage_events(workspace_id,occurred_at);
CREATE TABLE usage_resources (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 app_id TEXT NOT NULL, metric TEXT NOT NULL, quantity NUMERIC NOT NULL CHECK(quantity>=0),
 billable BOOLEAN NOT NULL DEFAULT true, micro_usd_per_unit NUMERIC NOT NULL CHECK(micro_usd_per_unit>=0), metered_at TIMESTAMPTZ NOT NULL
);
-- Captures applied compute changes in the same transaction as publication.
-- The cursor survives replicas/restarts; each change closes the preceding span.
CREATE FUNCTION meter_resource(resource_id TEXT, ws TEXT, app TEXT, new_metric TEXT,
 new_quantity NUMERIC, at_time TIMESTAMPTZ) RETURNS VOID LANGUAGE plpgsql AS $$
DECLARE r usage_resources%ROWTYPE; boundary TIMESTAMPTZ; until_time TIMESTAMPTZ; price NUMERIC;
BEGIN
 PERFORM pg_advisory_xact_lock(hashtextextended('usage/'||resource_id,0));
 SELECT * INTO r FROM usage_resources WHERE id=resource_id FOR UPDATE;
 IF FOUND THEN
  IF at_time<r.metered_at THEN RAISE EXCEPTION 'usage time moved backwards'; END IF;
  WHILE r.metered_at<at_time LOOP
   boundary := (date_trunc('month', r.metered_at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC';
   until_time := least(at_time,boundary);
   IF r.quantity>0 THEN
    INSERT INTO usage_events(id,workspace_id,app_id,metric,occurred_at,quantity,micro_usd_per_unit,billable)
    VALUES(resource_id||'/'||extract(epoch from r.metered_at)||'/'||extract(epoch from until_time),r.workspace_id,r.app_id,r.metric,r.metered_at,
      extract(epoch from until_time-r.metered_at)*r.quantity,r.micro_usd_per_unit,r.billable) ON CONFLICT DO NOTHING;
   END IF;
   r.metered_at:=until_time;
  END LOOP;
 END IF;
 SELECT micro_usd_per_unit INTO price FROM billing_prices WHERE metric=new_metric;
 INSERT INTO usage_resources(id,workspace_id,app_id,metric,quantity,micro_usd_per_unit,metered_at,billable)
 VALUES(resource_id,ws,app,new_metric,new_quantity,CASE WHEN EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=ws AND exempt) THEN 0 ELSE coalesce(price,0) END,at_time,NOT EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=ws AND exempt))
 ON CONFLICT(id) DO UPDATE SET billable=EXCLUDED.billable,metric=EXCLUDED.metric,quantity=EXCLUDED.quantity,micro_usd_per_unit=EXCLUDED.micro_usd_per_unit,metered_at=EXCLUDED.metered_at;
END $$;
CREATE FUNCTION stop_deleted_app_meter() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM meter_resource('activity/'||OLD.id,OLD.workspace_id,OLD.id,'app_seconds',0,clock_timestamp());
 PERFORM meter_resource('compute/'||OLD.id,OLD.workspace_id,OLD.id,'compute/standard/256',0,clock_timestamp());
 RETURN OLD;
END $$;
CREATE TRIGGER deleted_app_meter BEFORE DELETE ON apps FOR EACH ROW EXECUTE FUNCTION stop_deleted_app_meter();
ALTER TABLE workspace_billing ADD COLUMN suspended_reason TEXT NOT NULL DEFAULT '',
 ADD COLUMN suspended_at TIMESTAMPTZ, ADD COLUMN resume_requested BOOLEAN NOT NULL DEFAULT false;
CREATE TABLE billing_workloads (
 app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 suspended BOOLEAN NOT NULL DEFAULT true, updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE billing_invoices (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, period_start TIMESTAMPTZ NOT NULL, period_end TIMESTAMPTZ NOT NULL,
 customer_id TEXT NOT NULL, amount_cents BIGINT NOT NULL CHECK(amount_cents>=0),
 lines JSONB NOT NULL, stripe_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'pending',
 hosted_url TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE(workspace_id,period_start), CHECK(period_end>period_start)
);
CREATE UNIQUE INDEX billing_invoice_stripe_id ON billing_invoices(stripe_id) WHERE stripe_id<>'';
CREATE TABLE billing_webhook_events (
 id TEXT PRIMARY KEY, stripe_invoice_id TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE usage_checkpoints (id TEXT PRIMARY KEY, observed_until TIMESTAMPTZ NOT NULL);
ALTER TABLE workspace_billing ADD COLUMN billing_started_at TIMESTAMPTZ, ADD COLUMN cancelled_at TIMESTAMPTZ;
UPDATE workspace_billing SET billing_started_at=now() WHERE payment_method_id<>'';
ALTER TABLE usage_events ADD COLUMN invoice_id TEXT REFERENCES billing_invoices(id);
CREATE INDEX usage_events_unbilled ON usage_events(workspace_id,occurred_at) WHERE invoice_id IS NULL;

CREATE FUNCTION advance_resource(resource_id TEXT, at_time TIMESTAMPTZ) RETURNS VOID LANGUAGE plpgsql AS $$
DECLARE r usage_resources%ROWTYPE;
BEGIN
 PERFORM pg_advisory_xact_lock(hashtextextended('usage/'||resource_id,0));
 SELECT * INTO r FROM usage_resources WHERE id=resource_id FOR UPDATE;
 IF FOUND AND at_time>r.metered_at THEN
 PERFORM meter_resource(r.id,r.workspace_id,r.app_id,r.metric,r.quantity,at_time);
 END IF;
END $$;
CREATE TABLE billing_price_history(metric TEXT NOT NULL, effective_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),micro_usd_per_unit NUMERIC NOT NULL,PRIMARY KEY(metric,effective_at));
CREATE FUNCTION remember_billing_price() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' OR NEW.micro_usd_per_unit<>OLD.micro_usd_per_unit THEN
 INSERT INTO billing_price_history(metric,micro_usd_per_unit) VALUES(NEW.metric,NEW.micro_usd_per_unit);
 END IF;RETURN NEW;
END $$;
CREATE TRIGGER remember_billing_price AFTER INSERT OR UPDATE ON billing_prices FOR EACH ROW EXECUTE FUNCTION remember_billing_price();
CREATE TABLE usage_observations(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,app_id TEXT NOT NULL,metric TEXT NOT NULL,occurred_at TIMESTAMPTZ NOT NULL,quantity NUMERIC NOT NULL CHECK(quantity>=0));

CREATE TABLE billing_exemption_history(workspace_id TEXT NOT NULL,effective_at TIMESTAMPTZ NOT NULL,exempt BOOLEAN NOT NULL,PRIMARY KEY(workspace_id,effective_at));
INSERT INTO billing_exemption_history SELECT workspace_id,'-infinity'::timestamptz,exempt FROM workspace_billing;
-- Late usage first consumes the minimum already paid for its original month.
CREATE TABLE billing_minimum_credits(workspace_id TEXT NOT NULL,period_start TIMESTAMPTZ NOT NULL,remaining_micro_usd NUMERIC NOT NULL CHECK(remaining_micro_usd>=0),PRIMARY KEY(workspace_id,period_start));
CREATE TABLE billing_collection_config(singleton BOOLEAN PRIMARY KEY DEFAULT true CHECK(singleton),starts_at TIMESTAMPTZ NOT NULL);
