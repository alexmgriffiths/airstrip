-- Opt-in sign-in in front of an app, enforced by the ALB.
ALTER TABLE apps ADD COLUMN require_auth BOOLEAN NOT NULL DEFAULT false;
