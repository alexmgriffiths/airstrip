# infra

Core AWS stacks for the Airstrip platform, in CDK (Go). Deployed once per
account by an operator or by the `deploy` workflow. Everything an app needs is
published to SSM under `/{platform}/{stage}/...` (`internal/outputs/ssm.go` is the
contract). One stage per deployment (`STAGE`, default `sandbox`).

## Stacks, in deploy order

| Stack | Contents |
|---|---|
| `{platform}-{stage}-*` | Names below use the defaults' shape: `PLATFORM_NAME` (`airstrip`) and `STAGE` (`sandbox`) give `airstrip-sandbox-network` and so on. |
| `{platform}-{stage}-network` | VPC, public / private / isolated subnets, one NAT, S3 gateway endpoint, VPC flow logs and Route 53 Resolver DNS query logs (both to CloudWatch, 90 days; the egress evidence behind the Egress tab). No interface endpoints (NAT carries the few MB/day of AWS API traffic) |
| `{platform}-{stage}-platform` | ECS cluster `{platform}-{stage}`, Cloud Map namespace |
| `{platform}-{stage}-cdn` | The front door (ADR 0001): sites bucket, key-value store, three multi-tenant CloudFront distributions (static, serverless, container), one connection group, the control plane's tenant, access logs to CloudWatch. Every app hostname becomes a tenant the control plane creates. Cutting an existing platform over: deploy this stack, add the `alb.` record, move the wildcard CNAME; existing apps get tenants at the next control-plane boot and custom domains re-issue their certificates through the edge (briefly unserved in between). |
| `{platform}-{stage}-cert` | Wildcard ACM certificate for `{BASE_DOMAIN}` + `*.{BASE_DOMAIN}`, DNS-validated, retained on delete. Free. |
| `{platform}-{stage}-edge` | Internet-facing ALB (deletion-protected), HTTP→HTTPS, HTTPS listener with the wildcard cert, 404 default, access logs kept 90 days. Behind the cdn stack it is an origin reached as `alb.{BASE_DOMAIN}`; custom domains are CloudFront tenants, so nothing is added to this listener any more. The ALB is still reachable from the internet (its security group is not yet limited to CloudFront's origin-facing addresses); see ADR 0001 §12. |
| `{platform}-{stage}-data` | Postgres 16 `t4g.micro`, Multi-AZ, isolated subnets, encrypted, TLS required (`rds.force_ssl`), 14-day backups, final snapshot on delete, deletion protection, Postgres log to CloudWatch (30 days). SG has no ingress of its own |
| `{platform}-{stage}-billing` | Monthly cost budget + SNS topic `{platform}-{stage}-billing`; alerts at 50%, 80%, forecast 100%, actual 100%. Emails from `BUDGET_EMAILS` are subscribed (each must click the confirmation mail once) |
| `{platform}-{stage}-bastion` | AL2023 `t4g.micro`, SSM Session Manager only, developer IAM group for DB tunnels |
| `{platform}-{stage}-oidc` | GitHub OIDC provider and `GitHubActions-{platform}-{stage}` role for this repository's CI. Only created when `GITHUB_ORG` and `GITHUB_REPO` are both set |
| `{platform}-{stage}-build` | CodeBuild project running `builder/buildspec.yml`, its role (push to `{platform}/*` ECR, read build tokens), log group, a per-app buildpack cache bucket (30-day expiry), and the `{platform}/control-plane` ECR repo |
| `{platform}-{stage}-dex` | Dex OIDC broker (Fargate) at `dex.{BASE_DOMAIN}` (rule priority 2), federating to Google, for apps that require sign-in. Cloud Map registered for in-VPC gRPC (reachable only from the control plane's security group; the rule is added by the control-plane stack), a retained Secrets Manager client secret, in-memory storage. Reads its Google OAuth client from `/{platform}/{stage}/dex/*`. Its `{platform}/dex` ECR image is created and pushed by CI, not CDK |
| `{platform}-{stage}-control-plane` | Fargate service at `{platform}.{BASE_DOMAIN}` (rule priority 1), enumerated task role, and the `{platform}-{stage}-app-stack-role` CloudFormation service role used for per-app stacks |
| `{platform}-{stage}-telemetry` | OpenObserve, the platform's own traces, metrics and logs backend (`TELEMETRY_ENABLED`, default true): one Fargate task at `telemetry.{BASE_DOMAIN}` (rule priority 3) and `openobserve.{platform}-{stage}.local:5080` in the VPC, with every signal as files in the `{platform}-{stage}-telemetry-{account}` bucket (expired after the retention) and its metadata (streams, dashboards, alerts, users) in a database on the platform Postgres, so the task is disposable and loses at most a minute of ingest when replaced. The control plane issues its root password and metadata login at boot, so this stack deploys after the control plane. No collector: the control plane's SDK exports straight to it with basic auth. |
| `{platform}-{stage}-pooler` | PgBouncer in front of the platform's Postgres: two Fargate tasks at `pooler.{platform}-{stage}.local:6432`, one pool per app database in transaction mode, TLS both ways. Every app's `DATABASE_URL` points here. Holds no app password: clients authenticate with SCRAM against verifiers the control plane keeps in a table and PgBouncer passes the proof through. Its login and certificate live under `/{platform}/{stage}/pooler/*` (placeholders from `bootstrap-params.sh`, filled by the control plane at boot, so this stack deploys after the control plane). Its `{platform}/pooler` ECR image is built and pushed by CI |

`cdk deploy --all` orders them by their references (the pooler stack explicitly depends on the control plane).

## First deploy

```bash
export AWS_PROFILE=<your profile> AWS_REGION=us-east-1
export CDK_DEFAULT_ACCOUNT=<account id> CDK_DEFAULT_REGION=us-east-1
export BASE_DOMAIN=airstrip.example.com          # a domain you own; apps live under it
export GITHUB_ORG=<owner> GITHUB_REPO=<repo>   # where this repository lives, for CI trust
export OPERATOR_GITHUB_LOGINS=<your GitHub login>

make bootstrap                      # once per account/region
./scripts/bootstrap-params.sh create   # placeholder SecureStrings the control plane and Dex read
make deploy                         # all stacks
```

The deploy pauses at the `cert` stack until the ACM validation CNAME exists
at your DNS provider (a plain DNS record, no proxying). Fetch it with:

```bash
ARN=$(aws acm list-certificates --query "CertificateSummaryList[?DomainName=='$BASE_DOMAIN'].CertificateArn" --output text)
aws acm describe-certificate --certificate-arn "$ARN" --query 'Certificate.DomainValidationOptions[0].ResourceRecord'
```

One record validates both the apex and the wildcard, and ACM renews the
certificate automatically while it stays in place. To import an existing
certificate instead, export `CERT_ARN` before deploying.

Then:

1. Two plain DNS records: `alb.{BASE_DOMAIN}` → the ALB DNS name (edge
   stack output; the edge reaches container apps through it), and the
   wildcard `*.{BASE_DOMAIN}` → the connection group's routing endpoint
   (cdn stack output `RoutingEndpoint`). Without the cdn stack
   (`CDN_ENABLED=false`) point the wildcard at the ALB instead and every
   app is a container.
2. Push the control plane image to the `{platform}/control-plane` repo (the
   `deploy` workflow does this; by hand, `docker build --platform linux/amd64`
   then push with the tag you pass as `IMAGE_TAG`) and deploy the
   control-plane stack with that `IMAGE_TAG`.
3. Open `https://{platform}.{BASE_DOMAIN}/setup/github` and click through. This
   creates the GitHub App on your own account (add `?org=NAME` to create it
   on an organization; where it lives only decides who administers it). The
   App is both how repositories are read and how people sign in: its app id,
   private key, webhook secret and OAuth client id and secret all land in SSM
   automatically. Until sign-in is configured the page needs no session;
   after that it is operators only. Restart the service. Each workspace's
   admins then install the App on their own organization or account from
   Workspace → GitHub; that is what decides which repositories a workspace
   can deploy.
4. Sign in with GitHub. The logins in `OPERATOR_GITHUB_LOGINS` become
   operators on their first sign-in; everyone gets a personal workspace and
   can create more or be invited to others. Operators can promote further
   operators from the Operator page.
5. Only if apps should be able to require sign-in from their visitors (off
   by default): set the `DEX_ENABLED` repository variable (or env) to `true`
   so the `dex` stack is created, flip the `app-sign-in-gating` feature flag
   on (`./scripts/bootstrap-params.sh set FEATURE_FLAGS` with
   `{"app-sign-in-gating": true}`; the control plane picks it up within a
   minute), then create
   a Google OAuth client (web application) with one authorized redirect URI,
   `https://dex.{BASE_DOMAIN}/callback` (the Dex broker, used by every app
   that requires sign-in), and store it with
   `./scripts/bootstrap-params.sh set GOOGLE_CLIENT_ID` and
   `... set GOOGLE_CLIENT_SECRET`. The control plane's own sign-in never
   uses Google. Set `DEX_ALLOWED_DOMAIN` to pin app sign-in to one Google
   Workspace domain.
6. Only to charge workspaces for what they run (the payment gate): store a
   Stripe secret key and publishable key with
   `./scripts/bootstrap-params.sh set STRIPE_SECRET_KEY` and
   `... set STRIPE_PUBLISHABLE_KEY`, then roll the control plane. While the
   placeholders stand, the Billing page says billing is not set up and
   nothing is blocked. Prices default to Standard $7 / $15 / $30 and
   Reliable $25 / $50 / $100 per month for a 256 / 512 / 1024 CPU task,
   with a $5 workspace-month minimum; override with the `PRICE_*` and
   `BILLING_MINIMUM_USD` variables below.

### Upgrading a deployment that signed in with Google

The control plane no longer reads `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET`;
those move to `/{platform}/{stage}/dex/*` (`bootstrap-params.sh create` makes the
placeholders, `set GOOGLE_CLIENT_ID` writes them). Sign-in needs the GitHub
App's OAuth client: on the App's settings page on GitHub, generate a client
secret, set the callback URL to `https://{platform}.{BASE_DOMAIN}/auth/callback`,
turn on the "Email addresses" account permission, and store the pair with
`bootstrap-params.sh set GITHUB_CLIENT_ID` / `set GITHUB_CLIENT_SECRET`. On
the first boot the migration moves every existing user, app, allowlist rule
and audit row into one `default` workspace; the former admins own it and
become operators. Existing users are matched by email on their first GitHub
sign-in.

## Environment variables the stacks read

| Variable | Default | Purpose |
|---|---|---|
| `STAGE` | `sandbox` | Stack and parameter prefix; one stage per deployment |
| `PLATFORM_NAME` | `airstrip` | The platform slug (`^[a-z][a-z0-9]{1,15}$`); every stack, SSM path, repository, role and cluster name derives from it. Also the `PLATFORM` variable in CI and the Makefiles |
| `PRODUCT_NAME` | `Airstrip` | The display name, passed to the control plane for everything people read |
| `BASE_DOMAIN` | `airstrip.test` | App hostnames (`{slug}.{BASE_DOMAIN}`). Set it to a domain you own |
| `CERT_ARN` | none | Import an existing wildcard certificate instead of requesting one |
| `IMAGE_TAG` | `latest` | Control plane image tag |
| `GITHUB_ORG` / `GITHUB_REPO` | none | OIDC trust for CI (both required for the `oidc` stack): the owner and name of this repository. Not passed to the control plane; which repositories a workspace can deploy is decided by the GitHub App installations its admins attach |
| `OPERATOR_GITHUB_LOGINS` | none | Comma-separated GitHub logins that become platform operators on sign-in |
| `DEX_ENABLED` | `false` | Create the `dex` stack (the app sign-in broker) and wire the control plane to it. Off: no Dex task, no `DEX_*` on the control plane, and app sign-in is unavailable |
| `DEX_ALLOWED_DOMAIN` | none | Pin app sign-in (the Dex broker) to one Google Workspace domain |
| `BUILDSPEC_PATH` | `../builder/buildspec.yml` | Inlined into the CodeBuild project |
| `BUDGET_MONTHLY_USD` | `250` | Monthly cost budget line (billing stack) |
| `BUDGET_EMAILS` | none | Comma-separated addresses subscribed to budget alerts; set as the `BUDGET_EMAILS` repository variable for CI |
| `PRICE_STANDARD_256_USD` / `_512_` / `_1024_` | `7` / `15` / `30` | What a workspace pays per month for one always-on Standard (Fargate Spot) task of that CPU size; passed to the control plane when set |
| `PRICE_RELIABLE_256_USD` / `_512_` / `_1024_` | `25` / `50` / `100` | The same for the Reliable (on-demand Fargate) tier |
| `BILLING_MINIMUM_USD` | `5` | The least a workspace-month costs |
| `TELEMETRY_ENABLED` | `true` | Create the `telemetry` stack: the platform's own OpenObserve backend at `telemetry.{BASE_DOMAIN}`, which the control plane exports to over the private network. Ignored (no stack) when `OTEL_ENDPOINT` is set |
| `OPENOBSERVE_VERSION` | `v0.92.2` | The OpenObserve image tag (`public.ecr.aws/zinclabs/openobserve`) the telemetry stack runs; moved on purpose |
| `TELEMETRY_RETENTION_DAYS` | `30` | How long traces, metrics and logs are kept (at least 3) |
| `OTEL_ENDPOINT` | none | A hosted backend instead of the telemetry stack: the OTLP/HTTP base URL the control plane exports to (`https://ingest.us.signoz.cloud:443`, `http://jaeger:4318`); becomes `OTEL_EXPORTER_OTLP_ENDPOINT` in the task. Set as the `OTEL_ENDPOINT` repository variable for CI |

The Stripe keys are not environment variables: they are SecureStrings under
`/{platform}/{stage}/control-plane/` (`STRIPE_SECRET_KEY`,
`STRIPE_PUBLISHABLE_KEY`), created as placeholders by
`bootstrap-params.sh create` and filled with `bootstrap-params.sh set`.

| SecureString | Purpose |
|---|---|
| `OTEL_EXPORTER_OTLP_HEADERS` | Request headers for a hosted telemetry backend, `key=value` pairs separated by commas (SigNoz cloud: `signoz-ingestion-key=<key>`). Placeholder by default; ignored until `OTEL_ENDPOINT` is set. `bootstrap-params.sh set OTEL_EXPORTER_OTLP_HEADERS`, then roll the control plane. With the telemetry stack the control plane sets the header itself (basic auth with the root login) and this parameter is not read. |

The telemetry stack's own two SecureStrings live under
`/{platform}/{stage}/telemetry/` (`root-password`, `meta-dsn`): created as
placeholders by `bootstrap-params.sh create` and filled in by the control
plane at its first boot, never by hand. The root password is also how an
operator signs in at `https://telemetry.{BASE_DOMAIN}` (user
`telemetry@{BASE_DOMAIN}`): `aws ssm get-parameter --with-decryption --name
/{platform}/{stage}/telemetry/root-password`.

## Cost floor

Per account, always on: NAT (~$33/mo), RDS `t4g.micro` Multi-AZ (~$30/mo),
bastion (~$7/mo), ALB (~$22/mo), the control plane task (~$18/mo), the two
pooler tasks (~$18/mo), flow logs and Postgres logs in CloudWatch (a few
$/mo): roughly $136/mo. With `DEX_ENABLED=true` the Dex broker task adds
~$9/mo (256 CPU / 512 MiB), roughly $145/mo.
Apps run on Fargate Spot and add ~$3/mo each at 256 CPU / 512 MiB.
