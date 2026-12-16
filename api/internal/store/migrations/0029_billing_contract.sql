ALTER TABLE workspace_billing ADD COLUMN allow_overages BOOLEAN NOT NULL DEFAULT false;
CREATE TABLE billing_contract_config(singleton BOOLEAN PRIMARY KEY CHECK(singleton),minimum_usd NUMERIC NOT NULL CHECK(minimum_usd>0));
CREATE TABLE billing_limit_history (
 workspace_id TEXT NOT NULL, effective_at TIMESTAMPTZ NOT NULL,
 budget_micro_usd NUMERIC NOT NULL CHECK(budget_micro_usd>=0),
 PRIMARY KEY(workspace_id,effective_at)
);
CREATE TABLE billing_month_charges (
 workspace_id TEXT NOT NULL,period_start TIMESTAMPTZ NOT NULL,
 amount_micro_usd NUMERIC NOT NULL DEFAULT 0,PRIMARY KEY(workspace_id,period_start)
);
-- Carry forward charges already frozen by the earlier minimum-credit model.
INSERT INTO billing_month_charges(workspace_id,period_start,amount_micro_usd)
 SELECT e.workspace_id,date_trunc('month',e.occurred_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC',
 sum(e.amount_micro_usd)+coalesce(max(c.remaining_micro_usd),0)
 FROM usage_events e LEFT JOIN billing_minimum_credits c ON c.workspace_id=e.workspace_id AND c.period_start=date_trunc('month',e.occurred_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'
 WHERE e.billable AND e.invoice_id IS NOT NULL GROUP BY e.workspace_id,2;
ALTER TABLE usage_checkpoints ADD COLUMN checked_at TIMESTAMPTZ NOT NULL DEFAULT now();

CREATE FUNCTION remember_billing_limit() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE credit NUMERIC;
BEGIN
 IF TG_OP='UPDATE' AND (NEW.allow_overages,NEW.cap_usd) IS NOT DISTINCT FROM (OLD.allow_overages,OLD.cap_usd) THEN RETURN NEW; END IF;
 SELECT minimum_usd INTO credit FROM billing_contract_config WHERE singleton;
 IF credit IS NULL THEN RETURN NEW; END IF;
 PERFORM advance_resource(id,clock_timestamp()) FROM usage_resources WHERE workspace_id=NEW.workspace_id ORDER BY id;
 INSERT INTO billing_limit_history VALUES(NEW.workspace_id,clock_timestamp(),CASE WHEN NEW.allow_overages THEN NEW.cap_usd ELSE credit END*1000000);
 RETURN NEW;
END $$;
CREATE TRIGGER remember_billing_limit AFTER INSERT OR UPDATE ON workspace_billing FOR EACH ROW EXECUTE FUNCTION remember_billing_limit();

-- Each observation uses the authorization effective when it occurred. Raising
-- the limit never retroactively charges usage absorbed while overages were off.
CREATE FUNCTION authorized_month_usage(ws TEXT,month_start TIMESTAMPTZ,month_end TIMESTAMPTZ) RETURNS NUMERIC LANGUAGE sql STABLE AS $$
 WITH amounts AS (
 SELECT e.amount_micro_usd AS amount,
 sum(e.amount_micro_usd) OVER(ORDER BY e.occurred_at,e.id ROWS UNBOUNDED PRECEDING) AS running,
 coalesce((SELECT h.budget_micro_usd FROM billing_limit_history h WHERE h.workspace_id=ws AND h.effective_at<=e.occurred_at ORDER BY h.effective_at DESC LIMIT 1),1e30) AS budget
 FROM usage_events e WHERE e.workspace_id=ws AND e.billable AND e.occurred_at>=month_start AND e.occurred_at<month_end
 ) SELECT coalesce(sum(greatest(least(running,budget)-least(running-amount,budget),0)),0) FROM amounts
$$;
