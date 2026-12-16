-- A deployment model per app (docs/adr/0001-runtime-selection.md): static
-- files on the CDN, the framework's functions, or a container. Every app
-- that exists is a container, which is what it was.
--
-- runtime          what the app runs as; the customer's choice
-- detected_runtime what the last detection said the repository fits, and
--                  runtime_reason why, in plain words
-- runtime_notice   a banner the owner has not dismissed: a deployment moved
--                  the app to a container because the repository needs one
-- static_mode      how a static site's paths resolve (spa | pages)
-- shape_hash       the app's stack shape at the last stack operation; a
--                  matching render skips CloudFormation and changes the
--                  image or code directly
-- tenant_id        the app's CloudFront distribution tenant (its hostname
--                  at the edge)
--
-- A static or serverless deployment produces files rather than an image:
-- artifact is the S3 prefix the build uploaded, output one line about it.
-- Custom domains become tenants of their own at the edge, each with a
-- certificate CloudFront issues once the domain points at the platform.

ALTER TABLE apps
    ADD COLUMN runtime           TEXT NOT NULL DEFAULT 'container' CHECK (runtime IN ('static', 'serverless', 'container')),
    ADD COLUMN detected_runtime  TEXT NOT NULL DEFAULT '',
    ADD COLUMN runtime_reason    TEXT NOT NULL DEFAULT '',
    ADD COLUMN runtime_notice    TEXT NOT NULL DEFAULT '',
    ADD COLUMN runtime_notice_at TIMESTAMPTZ NULL,
    ADD COLUMN static_mode       TEXT NOT NULL DEFAULT '',
    ADD COLUMN shape_hash        TEXT NOT NULL DEFAULT '',
    ADD COLUMN tenant_id         TEXT NOT NULL DEFAULT '';

ALTER TABLE deployments
    ADD COLUMN artifact TEXT NOT NULL DEFAULT '',
    ADD COLUMN output   TEXT NOT NULL DEFAULT '';

ALTER TABLE app_domains
    ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
