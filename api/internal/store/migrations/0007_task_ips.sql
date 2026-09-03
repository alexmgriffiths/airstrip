-- Which private addresses each app's tasks have had. The egress evidence
-- (VPC flow logs and DNS query logs) is keyed by source IP, so this is what
-- lets a report attribute traffic to an app after the task is gone. Written
-- by the control plane once a minute, pruned after 30 days.
CREATE TABLE app_task_ips (
    app_id     TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    ip         TEXT NOT NULL,
    task_arn   TEXT NOT NULL,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, ip, task_arn)
);

CREATE INDEX app_task_ips_app_seen_idx ON app_task_ips(app_id, last_seen DESC);
