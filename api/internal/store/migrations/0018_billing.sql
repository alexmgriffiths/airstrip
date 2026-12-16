-- Billing: a payment card per workspace (Stripe), a monthly spending cap,
-- metered task-hours per app and day, and the tier an app runs on.
--
-- The control plane keeps only what the Billing page shows (Stripe's
-- customer id, the card's brand, last four digits and expiry); the card
-- itself lives with Stripe.

ALTER TABLE apps
    ADD COLUMN tier TEXT NOT NULL DEFAULT 'standard' CHECK (tier IN ('standard', 'reliable'));

CREATE TABLE workspace_billing (
    workspace_id          TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    stripe_customer_id    TEXT NOT NULL DEFAULT '',
    payment_method_id     TEXT NOT NULL DEFAULT '',
    payment_method_brand  TEXT NOT NULL DEFAULT '',
    payment_method_last4  TEXT NOT NULL DEFAULT '',
    payment_method_exp_month INT NOT NULL DEFAULT 0,
    payment_method_exp_year  INT NOT NULL DEFAULT 0,
    cap_usd               INT NOT NULL DEFAULT 25,
    exempt                BOOLEAN NOT NULL DEFAULT false,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One row per app, day (UTC) and tier: how many task-hours ran. The meter
-- adds replicas * 1.0 every hour; a tier change mid-day starts a new row.
CREATE TABLE usage_hours (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    app_id       TEXT NOT NULL,
    day          DATE NOT NULL,
    tier         TEXT NOT NULL CHECK (tier IN ('standard', 'reliable')),
    task_hours   NUMERIC NOT NULL,
    cpu          INT NOT NULL DEFAULT 256,
    PRIMARY KEY (workspace_id, app_id, day, tier)
);

CREATE INDEX usage_hours_workspace_day_idx ON usage_hours(workspace_id, day);
