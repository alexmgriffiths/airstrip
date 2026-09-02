-- Opt-in Google sign-in (fufild.com only) in front of an app, enforced by the ALB.
ALTER TABLE apps ADD COLUMN require_auth BOOLEAN NOT NULL DEFAULT false;
