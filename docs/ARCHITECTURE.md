# Airstrip architecture

Airstrip is a self-hosted deploy platform. It gives non-engineers the
Railway / Vercel / Netlify experience, "connect a GitHub repo, get a URL",
while every workload runs in one AWS account that a security team owns. The
point is not to block vibe-coding. The point is that the path of least
resistance now lands inside the controls instead of around them.

Airstrip is multi-customer: every user belongs to one or more **workspaces**,
and every app, Slack webhook and audit row belongs to one.
People who run the platform are **operators** and see across workspaces.

## Decisions already made

| Topic | Decision |
|---|---|
| Name | Configuration, not code. `PLATFORM_NAME` (default `airstrip`, a slug matching `^[a-z][a-z0-9]{1,15}$`) drives stack names, the SSM root, the cluster, the namespace, ECR repositories, roles, the in-container env var prefix and the repo settings file; `PRODUCT_NAME` (default `Airstrip`) is the display name people see. Both are read by `infra/internal/config` (`PlatformNameFromEnv`, `ProductNameFromEnv`) and passed to the control plane by its stack. The Go module path (`airstrip/api`, `airstrip/infra`) is the one place the name is code. |
| Account | One AWS account dedicated to the platform. No VPC peering to anything else. |
| Stage | One stage per deployment (`STAGE`, default `sandbox`). Apps do not get uat/prod environments. |
| Network | New VPC `10.50.0.0/16`; pick a range that does not overlap anything it might one day be peered with. |
| Ingress | One internet-facing ALB for the platform. Wildcard ACM cert for `*.{BASE_DOMAIN}` requested by the `cert` stack (free, DNS-validated once at your DNS provider, auto-renewed), wildcard CNAME at your DNS provider. A new app needs zero DNS or cert work. |
| Workspaces | The customer boundary. A user signs in with GitHub and gets a personal workspace; they can create more and invite others by a one-time link (email must match). Roles: `owner` (members, ownership), `admin` (settings: notifications, invites, making an app public), `member` (apps). Every `/api/v1/apps*` call is scoped to the session's current workspace; an app elsewhere does not exist for the caller. A user with the `operator` flag runs the platform: every workspace, the database levers. |
| Onboarding | One GitHub App for the platform, created in one click from `/setup/github`. Each workspace's admins install that App on their own GitHub organization or account from Workspace → GitHub (a signed install link; GitHub's setup URL brings them back and the installation is recorded against the workspace). A workspace lists and deploys the repositories its installations can see; an installation belongs to one workspace, and one the webhook saw before any workspace claimed it waits for an operator to attach it. Users pick a repo in the UI; pushes to the default branch deploy automatically. Which repositories are deployable is decided on GitHub: the ones the customer selects when installing the App (and changes later on GitHub) are exactly the ones the workspace can plan and deploy. There is no second list inside the product. |
| Builds | Cloud Native Buildpacks in CodeBuild: Heroku's builder for dynamic apps (it installs `node_modules` in place, which Next.js/Turbopack requires), Paketo for static sites (nginx via its web-servers buildpack). A repo `Dockerfile` is honored verbatim. Railpack and Nixpacks were rejected as Railway projects. |
| Deploy unit | One CloudFormation stack per app, synthesized by the control plane from a fixed template. Delete is one call and drift is visible. |
| Storage | Opt-in private S3 bucket per app in its own stack, public access blocked, versioned (old versions kept 30 days), `S3_BUCKET` injected, task role scoped to that bucket. Retention is per app: 30/90/365 days or keep forever; a kept-forever bucket survives app deletion. |
| Data | One Postgres instance for the platform. An app that asks for a database gets its own `DATABASE` and `ROLE`; the URL is written to SSM (`sslmode=require`, and the server refuses plaintext). Apps reach it through a connection pooler (PgBouncer, transaction mode, one pool of three server connections per app database, TLS both ways), so however many client connections an app opens, the instance sees a handful; `DATABASE_DIRECT_URL` bypasses the pooler for migrations and anything that needs a session of its own. Every database comes with per-app limits that Postgres enforces itself (10 connections, 30 s statements, 60 s idle-in-transaction, 5 s lock wait, 8 MB `work_mem`, 512 MB temp disk, no parallel workers so one query is one core); they are set on the app's role at every provision and re-applied at control-plane boot, so a leaked pool or a runaway query in one app cannot slow the others. Each database also comes with 2 GB of storage. What the limits cannot catch, the `dbguard` package does: it reads the instance's counters every 30 s and steps in on an app that keeps the server busy for everyone (see Guardrails). Every build ships the AWS RDS certificate bundle at `/workspace/.platform/rds-global-bundle.pem`, and an app with a database gets `NODE_EXTRA_CA_CERTS` and `PGSSLROOTCERT` pointing at it, so Node's `pg`, which verifies the chain, connects without any app-side setting. A Dockerfile app decides its own layout: copy the source tree and set `NODE_EXTRA_CA_CERTS` yourself, or connect with `uselibpqcompat=true`. Redis is an opt-in sidecar inside the app's own task (`localhost:6379`, private to the task, no persistence). |
| Secrets | Only SSM SecureString under `/{platform}/{stage}/apps/{slug}/*` (app variables) and `/{platform}/{stage}/workspaces/{id}/*` (a workspace's Slack webhook). The control plane never stores values, only key names and who changed them. Task roles can read only their own prefix. |
| Auth | Sign in with GitHub, through the GitHub App's own OAuth client (no separate identity provider for the control plane). The callback reads the profile and the primary verified email; a first sign-in creates a personal workspace; logins in `OPERATOR_GITHUB_LOGINS` become operators. Sessions are an HMAC cookie carrying the user id and the current workspace id. |
| App sign-in | Behind the `app-sign-in-gating` feature flag, **off by default**: with it off every app is public, `requireAuth` is forced to false without error or audit, `airstrip.json`'s `deploy.requireSignIn` only warns, no `authenticate-oidc` rule is rendered, the Dex client is never managed, and the Dex settings (and the Dex stack itself, `DEX_ENABLED`) are optional. The gating code stays in place; only the flag decides. When on: every web app requires a Google sign-in before the ALB forwards to it (an `authenticate-oidc` listener action), optionally pinned to one Workspace domain with `DEX_ALLOWED_DOMAIN`. It is on by default; making an app public is a workspace admin action, audited as `app.public`, and `airstrip.json` can turn sign-in on but never off. The identity broker is self-hosted [Dex](https://dexidp.io), which federates to Google: Google registers exactly one redirect URI (Dex's `/callback`), and the control plane keeps Dex's single `{platform}-apps` OAuth client in sync with the app callbacks over Dex's gRPC API, so gating any app stays one-click. The Google client lives with the Dex stack; the control plane never sees it. |
| Stack | Go control plane (`api/`), React + Vite UI with Storybook (`web/`), Go CDK for core infra (`infra/`), CodeBuild spec (`builder/`). |
| App kinds | Chosen in the wizard: a **website** (always on, gets an address) or a **scheduled job** (no address, no always-on task; its start command runs on a schedule and exits, the way a Railway service with a cron schedule does). A job app's schedule lives in the header and is edited there; it gets a Runs tab instead of Metrics. |
| Jobs | A command run inside the app's own image on a schedule, as a one-off task (EventBridge Scheduler → `ecs:RunTask` from the app's task definition, rendered into the app's stack). Same image, variables, database and roles as the service; nothing in common with it. The control plane records runs and stops one that outlives its limit. |
| Naming | An app has a display name (unique per workspace) and a slug: the name plus four random characters (`api-7f3k`). The slug is the hostname label and everything in AWS derives from it (stack, ECR repo, log group, SSM prefix, bucket, database), so two workspaces can both have an `api`. |
| Tiers | Every app runs on one of two tiers, chosen at creation and changeable in Settings (a change redeploys the live image, like sizing). **Standard** (the default) is Fargate Spot: the same per-task isolation at roughly a third of the price; ECS restarts a reclaimed task. **Reliable** is on-demand Fargate. The tier is the capacity provider strategy of the app's service and of its job schedules; `apps.tier` carries it and the usage meter prices by it. |
| Billing | A workspace pays by card, held by Stripe (`STRIPE_SECRET_KEY` / `STRIPE_PUBLISHABLE_KEY` in SSM; net/http only, no SDK). The control plane stores the customer id and what the Billing page shows (brand, last four, expiry month and year); never a card. Usage is metered in task-hours: at the top of every hour, every web app whose stack exists with at least one instance adds `replicas × 1` to `usage_hours` for its tier and CPU size; the month-to-date is that at the tier prices (`PRICE_{STANDARD,RELIABLE}_{256,512,1024}_USD`, monthly per 730 task-hours), floored at `BILLING_MINIMUM_USD` (default 5). The gate (`billing.Gate`, handed to `deploy` as a function so deploy never imports billing) is asked before an app is created and before a manual or push deployment starts: no card → `no_card`, month-to-date at the cap (`cap_usd`, default 25, `5..10000`) → `capped`; the API answers `402` and a blocked push becomes a failed deployment carrying the message. Running apps are never stopped by the cap. Operators can exempt a workspace. Without Stripe keys the page says billing is not set up and nothing is blocked. Charging the card is not built yet: the meter and the Stripe customer with a default payment method are in place; invoicing is the next step. |
| Custom domains | A workspace admin adds a hostname of the customer's own to a web app (up to 4 per app). Each gets its own ACM certificate, DNS-validated by the customer (the validation CNAME and the route CNAME to `{slug}.{BASE_DOMAIN}` are shown on the Domains tab); once issued the control plane attaches it to the shared HTTPS listener (SNI) and redeploys the app so its listener rule matches the domain alongside its platform address. Removing a domain detaches and deletes the certificate and redeploys. Two AWS quotas shape it: 5 hostnames per rule condition (the platform address plus 4 custom domains, hence the ceiling) and 25 certificates per listener by default (the `domains` watcher marks a domain `failed` with a clear message when that is hit; raise it with AWS). ACM gives 72 hours for the validation record. |
| Runtimes | Every web app runs as one of three (`docs/adr/0001-runtime-selection.md`), chosen from the framework at creation and re-checked on every deployment: **Static site** (the built files in the sites bucket, served by the edge; nothing runs), **Serverless** (the framework adapter's output: assets in the sites bucket, the server as zipped Lambda functions behind function URLs; OpenNext for Next.js, Nitro for Nuxt), **Container** (a Fargate service behind the load balancer, as every app was). `deploy.runtime` in the settings file and Settings → Build and run override it. A repository that comes to need a server moves to a container on that deployment and says so; the reverse is only offered. Jobs and Redis are container-only; static sites have no variables, database or storage. |
| Edge | One CloudFront **connection group** the wildcard CNAME points at, and three **multi-tenant distributions**, one per runtime (`cdn` stack). Every app hostname is a **tenant** the control plane creates (the control plane's own and Dex's from CDK); a custom domain is a tenant of its own with a certificate CloudFront issues once the domain points at the platform. Static and serverless deploys are an entry per hostname in a **key-value store** the distributions' functions read. The load balancer is reached through `alb.{BASE_DOMAIN}` and admits only the edge. |
| Deploys without CloudFormation | The app record is the truth for a stack's shape (`shape_hash`). A deployment whose shape is unchanged registers a task definition revision and updates the service directly (container), or swaps the function code (serverless); CloudFormation runs only when the shape changes. |
| Out of scope for v1 | Per-branch preview URLs, autoscaling, multiple stages. |

## Components

```
                     ┌──────────────────────────────────────────────────────┐
  GitHub ──webhook──▶│  control plane (api/)  Go, Fargate, only thing with  │
  GitHub sign-in ───▶│  AWS creds. Serves web/ and the JSON API.            │
  browser ──────────▶│                                                      │
                     └───┬────────────────┬───────────────────┬─────────────┘
                         │ StartBuild     │ Create/UpdateStack │ PutParameter
                         ▼                ▼                    ▼
                    CodeBuild        CloudFormation           SSM
                    (builder/)       one stack per app     /{platform}/{stage}/apps/{slug}/*
                         │                │
                         ▼                ▼
                       ECR ───────▶ ECS Fargate task ◀── ALB host rule {slug}.{baseDomain}
                    {platform}/{slug}         │
                                          ▼
                                  platform Postgres (own DATABASE + ROLE per app)
```

### `infra/` — core stacks (CDK, Go)

Deployed once by an operator, read-only to everything else. Publishes its
outputs to SSM under `/{platform}/{stage}/...` (see `infra/internal/outputs/ssm.go`
for the contract).

| Stack | Contents |
|---|---|
| `{platform}-{stage}-network` | VPC 10.50.0.0/16, public / private / isolated subnets (ALB and RDS require two AZs; subnets are free), one NAT, free S3 gateway endpoint, VPC flow logs (all traffic) and Route 53 Resolver DNS query logs to CloudWatch for 90 days: the egress evidence behind each app's Egress tab. No interface endpoints: measured traffic was a few MB/day, cents via NAT versus ~$7/AZ/month each. |
| `{platform}-{stage}-platform` | ECS cluster `{platform}-{stage}` with Container Insights and FARGATE/FARGATE_SPOT capacity providers, Cloud Map namespace `{platform}-{stage}.local`. |
| `{platform}-{stage}-cert` | Wildcard ACM certificate, DNS-validated, retained on delete. |
| `{platform}-{stage}-edge` | Internet-facing ALB with deletion protection, HTTP→HTTPS redirect, HTTPS listener with the wildcard cert, TLS 1.3 policy, 404 default, access logs to S3 for 90 days. Behind the cdn stack it is an origin, reached as `alb.{BASE_DOMAIN}`. |
| `{platform}-{stage}-cdn` | The front door (ADR 0001; `CDN_ENABLED`, default true): the sites bucket (`{platform}-{stage}-sites-{account}`: static builds and serverless artifacts under `{slug}/{sha}/`, ISR caches under `{slug}/cache/`, the platform's pages and function wrappers under `_platform/`), a key-value store of edge entries, three CloudFront Functions, three multi-tenant distributions (static → S3; serverless → function URLs by tenant parameter plus S3 for assets; container → the ALB), one connection group, tenants for the control plane and Dex, the origin secret the serverless functions check, and the distributions' access logs to CloudWatch for 14 days (static apps' Logs and Metrics tabs). |
| `{platform}-{stage}-data` | Postgres 16 `t4g.micro`, Multi-AZ, in isolated subnets, encrypted, TLS required by the server, 14-day backups, final snapshot on delete, deletion protection, Postgres log exported to CloudWatch. Its security group has no rules of its own; consumers add ingress. |
| `{platform}-{stage}-billing` | The account's one cost alarm: a monthly budget (`BUDGET_MONTHLY_USD`, default 250) notifying an SNS topic at 50% and 80% of the line, when the forecast crosses it, and when actual spend does; `BUDGET_EMAILS` subscribe to the topic. |
| `{platform}-{stage}-bastion` | `t4g.micro` AL2023 reachable only through SSM Session Manager, plus an IAM group for developers who need a DB tunnel. |
| `{platform}-{stage}-oidc` | GitHub OIDC provider and `GitHubActions-{platform}-{stage}` role, trusted only by this repository's `main` branch (`GITHUB_ORG`/`GITHUB_REPO`, both required). Used by `.github/workflows/deploy.yml`. |
| `{platform}-{stage}-build` | One CodeBuild project (privileged, medium) with `builder/buildspec.yml` inlined at synth time, a role that can push to `{platform}/*` in ECR and read build tokens under `/{platform}/{stage}/build/tokens/*`, a two-week log group, and the `{platform}/control-plane` ECR repo (here so the image can be pushed before the service exists). |
| `{platform}-{stage}-dex` | Optional (`DEX_ENABLED`, default false; without it the control plane gets no `DEX_*` settings, no secret grant and no gRPC security-group rule). The self-hosted [Dex](https://dexidp.io) OIDC broker: a small Fargate service at `dex.{baseDomain}` (listener rule priority 2) that federates to Google (its OAuth client under `/{platform}/{stage}/dex/*`). It registers in Cloud Map so the control plane can reach its gRPC API in-VPC to manage the one `{platform}-apps` OAuth client; that API is plaintext and unauthenticated, so its security group admits only the control plane's task (app tasks in the same VPC cannot reach it). Its client secret is a retained Secrets Manager secret. Storage is in-memory; the control plane recreates the client on boot. The `{platform}/dex` ECR image is created and pushed by CI. |
| `{platform}-{stage}-control-plane` | Fargate service at `{platform}.{baseDomain}` (listener rule priority 1), execution role that reads `/{platform}/{stage}/control-plane/*`, the enumerated task role below, and the `{platform}-{stage}-app-stack-role` CloudFormation service role that per-app stacks run under. Reads the Dex client secret from Secrets Manager and reaches Dex over gRPC. |
| `{platform}-{stage}-pooler` | PgBouncer in front of the platform's Postgres: two Fargate tasks at `pooler.{platform}-{stage}.local:6432`. Holds no app password. Clients authenticate with SCRAM against verifiers the control plane keeps in `pooler.auth` (the same verifier is the role's password on the server), and PgBouncer passes the proof through. Its own login and TLS certificate live under `/{platform}/{stage}/pooler/*`, issued by the control plane at boot from a private CA it also keeps there, so the stack deploys after the control plane. Every build appends that CA to the certificate bundle in the image. |

`infra/scripts/bootstrap-params.sh` creates the control plane's SecureString parameters (GitHub App id, key, webhook secret, OAuth client id and secret, session secret, the Stripe keys, `FEATURE_FLAGS` as `{}`, and `OTEL_EXPORTER_OTLP_HEADERS`) and the Dex broker's two (Google client) as placeholders; `/setup/github` fills the GitHub ones, an operator sets the rest.

### `api/` — control plane (Go)

Stdlib-only HTTP server. Four third-party dependencies, each deliberate: pgx
(Postgres), the AWS SDK, the OpenFeature Go SDK
(`github.com/open-feature/go-sdk`, the vendor-neutral flag API; see
[Feature flags](#feature-flags)), and OpenTelemetry (`go.opentelemetry.io/otel`
with its OTLP/HTTP exporters, the `otelhttp`, `otelgrpc`, `otelaws` and
`runtime` instrumentation from `go.opentelemetry.io/contrib`, the `otelslog`
log bridge, and `github.com/exaring/otelpgx` for pgx; see
[Observability](#observability)). Packages:

| Package | Role |
|---|---|
| `config` | Env-driven configuration. Secrets arrive from SSM via ECS; locally from the shell. Fails fast in AWS if anything required is missing. |
| `features` | The feature-flag registry (keys and defaults) evaluated through OpenFeature; `Enabled(ctx, key, Context{WorkspaceID, UserID})` and `Snapshot` for the API. See [Feature flags](#feature-flags). |
| `httpserver` | Routes, middleware, `/healthz`, `/readyz`, `/webhooks/github`, `/api/v1/*`. |
| `ghapp` | GitHub App client: RS256 app JWTs, installation lookups and per-installation tokens, repo listing per installation, branch heads, a contents-API snapshot for detection, webhook verification (`push`, `installation`, `installation_repositories`), and the manifest flow for one-click app creation (which also yields the OAuth client sign-in uses and points the App's setup URL at the control plane). |
| `repoconfig` | Reads a repository's `airstrip.json` (see `docs/AIRSTRIP_JSON.md`) and lays it over the detected plan; bad values become warnings, never a hard stop. Read at creation to pre-fill the wizard, and again on every build (`deploy.applyRepoConfig`) so the file owns whatever it mentions; the owned keys are stored on the app and shown in Settings. Never changes the kind, never removes data, skipped on rollbacks. |
| `detect` | Framework detection producing a build plan (builder, build command, start command, output dir, buildpack env) and the runtime decision (`runtime.go`): a table over the manifest and four framework config files, never a guess about behavior; `Supports` says whether a chosen runtime fits a framework. |
| `domain` | Core types: `User`, `Workspace`, `Membership`, `Invite`, `App` (name and slug), `Deployment`, `EnvVar`, resource ceilings. |
| `store` | pgx persistence with embedded SQL migrations; one method per query. Apps and audit rows carry a workspace id; migration `0015` moved everything that existed into one `default` workspace, and `0019` dropped the per-workspace repository gate it had carried. |
| `auth` | Sign in with GitHub (the App's OAuth client): code exchange, `/user` + `/user/emails` for the primary verified address, upsert by GitHub id, personal workspace on first sign-in, operator bootstrap from `OPERATOR_GITHUB_LOGINS`. HMAC-signed session cookie carrying user and current workspace. `RequireUser` resolves the workspace and the caller's role; `RequireWorkspace`, `RequireWorkspaceAdmin`, `RequireOperator` are the rings; `Sec-Fetch-Site` CSRF check. |
| `awsx` | Thin interfaces over SSM, CodeBuild, CloudFormation, ECR, CloudWatch Logs, Secrets Manager, ACM (`Certificates`) and the ALB listener's certificate list (`Listeners`), so `deploy` and `domains` are testable with fakes. |
| `domains` | Custom domains as edge tenants. `Add` validates the hostname (a plain DNS name, never under `BASE_DOMAIN`), asks the billing gate hook, enforces the per-app ceiling and records the domain as `pending`; `Run` is the watcher that every 60 s (only while something is pending or issuing) creates the domain's tenant on the app's distribution with a CloudFront-managed certificate, then waits for the customer's CNAME to point at `{slug}.{BASE_DOMAIN}` (CloudFront validates over HTTP; no validation record), marks the domain `active`, writes its edge entry (static and serverless) or redeploys the app (container, so its listener rule matches the host) and posts to Slack; `failed` carries the certificate's state in words. `Remove` reverses it; `RemoveTenants` does so for every domain when the app is deleted; `RefreshTenants` moves the domain tenants with the app on a runtime change. `ActiveHosts` feeds `deploy` through its `ExtraHosts` hook, so neither package imports the other. |
| `stacktemplate` | Pure function from `Spec` to the per-app CloudFormation JSON: the container shape (`template.go`) or the serverless one (`serverless.go`: functions, URLs, role, security group, ISR queue and table, optional warmer). `ShapeHash` is the template with the image or artifact blanked; a deploy whose hash matches the app's skips CloudFormation. A static app has no stack. |
| `provision` | Per-app `DATABASE` + `ROLE` on the platform's Postgres, URLs returned for SSM (`DATABASE_URL` through the pooler, `DATABASE_DIRECT_URL` straight to the instance); applies the per-app limits (`provision.DefaultLimits`) to the role, re-applies them for every database app at boot, and with a pooler stores the role's password as a SCRAM verifier it also writes to `pooler.auth`. |
| `pooler` | What the control plane does for the connection pooler: SCRAM verifiers, the private CA and the pooler's certificate (issued once into SSM at boot, `Service.SetupPooler`), its login and `pooler.auth` table, and enrollment of apps provisioned before the pooler existed (credentials rotated, app redeployed, audited as `database.pooled`). |
| `dbguard` | Watches the platform's Postgres (`pg_stat_database`, `pg_stat_activity`, `pg_database_size`) every 30 s and moves each app database through the rungs: notice, cooldown (one connection for an hour), suspension (no connections until an admin lifts it); read-only at the storage cap. Audits every step, posts to Slack, and stores the owner-facing reason on the app. The admin API's lift / cooldown / suspend levers call into it. |
| `schedule` | Turns "every 15 minutes" or a five-field cron line into an EventBridge expression and a sentence. |
| `egress` | Records each app's task addresses once a minute and builds the Egress tab: two Logs Insights queries (DNS query log, VPC flow log) joined on those addresses. |
| `billing` | The payment gate: a Stripe client over net/http (customers, SetupIntents, payment methods; Bearer auth, idempotency keys, Stripe's own error messages), the price table and month-to-date math, the hourly usage `Meter`, the `Service` behind the Billing routes, and the `Gate` whose `Hook()` deploy asks before creating or deploying an app. |
| `deploy` | The state machine. `Service` methods are the commands (create, trigger, env, database, delete); `Run` is the worker that polls CodeBuild and CloudFormation every 10 s and advances each deployment one step. Resumable from the database after a restart. |
| `telemetry` | OpenTelemetry setup: `Init` installs the OTLP/HTTP trace, metric and log exporters (no-ops without an endpoint), the W3C propagators, the runtime metrics and the control plane's own instruments; `NewLogHandler` is the slog fan-out (stdout JSON plus the OTel bridge). See [Observability](#observability). |

The deploy worker is covered by `internal/deploy/worker_test.go` with in-memory fakes: happy path, scan failure, the per-workspace scan policy (a warned class goes live with its findings, a blocking one fails the build) and the admin override, rollback, push filtering, env-change redeploy, full deletion, and a headless job-app deploy. `internal/store/store_integration_test.go` runs every migration and the app/job/run/audit queries against a real Postgres when `AIRSTRIP_TEST_DATABASE_URL` is set:

```bash
docker run -d --rm --name airstrip-ws-pg -e POSTGRES_PASSWORD=test -e POSTGRES_DB=airstrip -p 55438:5432 postgres:16
AIRSTRIP_TEST_DATABASE_URL='postgres://postgres:test@localhost:55438/airstrip?sslmode=disable' \
AIRSTRIP_TEST_ADMIN_URL='postgres://postgres:test@localhost:55438/postgres?sslmode=disable' go test -race ./...
```

The same database drives `internal/httpserver/server_integration_test.go`
(workspace scoping, the member / admin / owner / operator rings, invitations,
the last-owner rule, all through the real router) and
`internal/provision/postgres_integration_test.go`. The store test also seeds
a pre-workspace database and runs the backfill migration against it.

The per-app CloudFormation templates can be checked against the resource schemas with cfn-lint: `CFN_LINT_OUT=/tmp/cfn go test ./internal/stacktemplate/ -run TestWriteForLint` writes three representative templates there (the fake `vpc-1` / `subnet-a` ids trip the id-pattern rules; everything else must be clean).

### `web/` — UI (React + Vite + TypeScript)

Single-page app served by the control plane from `STATIC_DIR` with SPA
fallback. Screens: sign in, apps board (card grid), new-app wizard (pick repo
→ configure from the detected plan → confirm → create), app detail with
Overview / Deployments / Logs / Jobs / Settings tabs (a job app gets Runs instead of Jobs and Metrics) (variables and add-ons are
settings sections) plus Database and Storage tabs while those add-ons are
attached, a Workspace page (members, invitations, notifications,
audit) and an Operator page (users, workspaces, the
database guard). The Database tab
connects with the app's own Postgres role and offers an audited SQL console;
the Storage tab is an S3 browser using presigned URLs, so file bytes never
pass through the control plane. Redis has no tab: it is a localhost sidecar,
and "flush" is a restart. A Metrics tab (and last-hour tiles on Overview)
reads ECS CPU/memory and ALB request/5xx counts from CloudWatch. An Egress
tab (admins only; it is moderation evidence, not something app owners see)
lists every hostname the app's tasks looked up and every endpoint
outside the VPC they connected to (DNS query log + flow log, joined on the
task addresses the control plane records once a minute); HTTPS paths are
not visible, hostnames and endpoints are. Deployment
events (started, live, failed, rolled back) post to the workspace's Slack
incoming webhook kept in SSM; apps can opt out. Talks only
to `/api/v1` per `docs/API.md`. Hand-written CSS driven by one token file,
light and dark, one runtime dependency (react-router) plus bundled Inter and
JetBrains Mono. Every visual piece is a component under `web/src/ui` with a
Storybook story; pages compose them. Polls only while a deployment is in
flight.

### `builder/` — build execution (CodeBuild)

Buildpack builds keep their layer cache (installed `node_modules`, package
manager caches) in a per-app prefix of the build stack's cache bucket,
restored before `pack build` and saved after a successful one, so a rebuild
on any host starts warm; entries expire after 30 days. Dockerfile builds use
their own layers.

`buildspec.yml` clones the exact commit with a one-hour installation token
(read from SSM, never a plaintext env var), builds with `docker build` or
`pack build` (builders and run images from the ECR mirror `{platform}/mirror`,
refreshed weekly by `.github/workflows/mirror.yml`, so no build ever pulls
from Docker Hub and its anonymous rate limit), runs Trivy over HIGH/CRITICAL findings, and pushes to
ECR tagged with the commit sha. The control plane resolves the digest from
ECR afterwards. `local-build.sh` reproduces the build phase on a laptop.

The gate scans once to JSON, prints the table, then writes one
`SCAN_FINDING {json}` line per finding and one `SCAN_VERDICT {totals}` line
that also carries the per-class counts and which classes stopped the build.
Whether a class stops it is the workspace's decision, passed in per build as
`SCAN_VULNERABILITIES` and `SCAN_SECRETS` (`warn` | `block`, defaulting to
`warn` and `block`); the build exits non-zero only for a class set to
`block` that found something. The control plane reads those lines
back with a filtered CloudWatch query once the build ends, keeps the
findings on the deployment whether or not they stopped it, and records which
class did.

## Flows

### Create an app

1. User signs in with GitHub and lands in their current workspace.
2. UI lists repos the workspace's GitHub App installations can see (the
   union, suspended installations skipped); every one of them is
   deployable. The app remembers which installation its repository is
   reached through.
3. User picks a repo and a name (unique in the workspace). The control plane
   derives the slug (`name-7f3k`), which becomes the DNS label; both are
   immutable.
4. Control plane fetches the tree at the default branch, runs `detect`, and
   shows the plan. User can edit build command, start command, output dir,
   port, root dir, and toggle "add a Postgres database".
5. On create: ECR repo, SSM prefix, and (if requested) database and role are
   provisioned. The first deployment is enqueued for the branch head.

### Push to default branch

1. GitHub delivers `push`; signature is verified against the webhook secret.
   The payload names the installation it came through, and that
   installation belongs to one workspace: only that workspace's apps backed
   by the repository deploy (an app that does not know its installation yet
   learns it here). Another workspace backed by the same repository through
   its own installation gets its own push.
2. Non-default-branch and delete events are acknowledged and ignored. A push
   that arrives while a build is running cancels that build and deploys the
   newer commit (`deploy.superseded`); one that arrives during a rollout is
   queued on the app and deploys the moment the rollout ends
   (`deploy.push_queued`). A push is never dropped.
3. A `Deployment` row is created and a CodeBuild build started with the app's
   plan as environment overrides plus a fresh installation token. If an image
   tagged with that commit already exists in ECR (a retry after a failed
   rollout, "Deploy now" on the current head), the build is skipped and the
   rollout reuses it: app image tags are immutable, so a rebuild could only
   fail at the push.
4. On build success (and Trivy pass) the control plane updates the app's
   CloudFormation stack with the new image digest. A stack operation still
   in progress after 25 minutes is treated as a CloudFormation stall (seen
   once on 2026-09-03: the IAM role handler never came back after creating
   the roles). A first creation is cancelled by deleting the half-made stack
   and retried once automatically with the same image (`deploy.stalled` in
   the audit log); an update is left to finish or roll back on its own while
   the previous version keeps serving. Either way the deployment is marked
   failed with that explanation. Before a first creation
   of an app with storage, an empty bucket left behind by an earlier failed
   attempt is removed (audited as `storage.orphan_removed`); a bucket with
   files in it blocks the creation with a plain reason instead. ECS performs a rolling
   deployment with a circuit breaker; failure rolls back automatically.
5. The UI polls deployment status and streams CloudWatch logs. While a
   rollout waits on health checks, the control plane reads the target
   group's health and says what the load balancer sees ("the health check
   at /healthz answered 404 (not found), so the app does not serve that
   path"); a rollback keeps that detail as the reason. A creation that is
   still unhealthy at the 25-minute limit is cancelled with the same
   explanation.

### Env vars

Writes go straight to SSM as SecureString under the app prefix. The task
definition references parameters by ARN (`secrets:` in ECS), so values never
pass through the control plane's database or logs. Changing a value triggers a
redeploy so the task picks it up.

### Delete an app

Stack delete removes service, task definition, target group, listener rule,
log group, and task role. The control plane then deletes the ECR repo, the SSM
prefix, and (if it was provisioned) the database and role. Every step is
written to `audit_log`.

## What the operator can do

Airstrip is self-serve. A customer creates and deletes their own workspace,
closes their own account, hands ownership over, recovers their own database,
claims their own GitHub App installation, and raises their own limits by
moving an app up a tier. Where something is capped, the message names the
tier that raises it — never a person to write to.

Four things are left with whoever runs the platform, and each is left there
for a reason a customer cannot settle on their own:

| Kept with the operator | Why |
|---|---|
| **Billing above the cap** | The monthly cap is the customer's to set between $5 and $10,000 (`PUT /api/v1/workspace/billing/cap`). Above that maximum somebody has to accept the exposure on the platform's card, which is the platform's money, not the customer's setting. Exempting a workspace from the gate (`PUT /api/v1/operator/workspaces/{id}/billing`) is the same call. |
| **Abuse** | Suspending an account or an app that is hurting other customers, or the platform's standing with AWS and GitHub, is a decision against the customer's interest. Nothing self-serve can make it. |
| **Platform faults** | An AWS service quota (ALB certificates, Fargate capacity), a missing permission on the platform's own IAM roles, a control plane that is misconfigured. The customer did not cause these and cannot fix them, so these are the only messages that still point at us. |
| **Moderation evidence** | The platform audit across every workspace (`GET /api/v1/operator/audit`), the user list and the operator flag, the shared-instance view of the database, and per-app egress. This is what an abuse decision is made on; it spans workspaces, so it cannot live inside one. |

Attaching a GitHub App installation to a workspace
(`PUT /api/v1/operator/github/installations/{id}`) stays as a fallback, not
as the path: an installation is normally claimed by whoever administers the
GitHub account it sits on, and the operator route only covers the ones
GitHub will not confirm for anybody.

The database guard is the shape to copy. It still steps in on its own — a
notice, a cooldown, a suspension — but every rung expires, and a workspace
admin ends one early with `POST /api/v1/apps/{name}/database/resume`, once a
day per app. The operator's levers stay for the abuse case; they are not how
a customer gets their database back.

## Feature flags

Flags are evaluated through [OpenFeature](https://openfeature.dev) (`github.com/open-feature/go-sdk`), so call sites use the vendor-neutral API and a flag platform (LaunchDarkly, Flagsmith, flagd, ...) can replace the provider later without touching them. `api/internal/features` is the registry: every flag is declared there with its key and default, and an unknown key evaluates to false.

| Flag | Default | Gates |
|---|---|---|
| `app-sign-in-gating` | off | Sign-in in front of web apps (Dex, `authenticate-oidc`, `requireAuth`) |
| `custom-domains` | on | Custom domains |
| `reliable-tier` | on | The reliable (on-demand) tier |
| `workspace-invites` | on | Inviting people to a workspace |
| `scheduled-jobs` | on | Scheduled job apps |

Values come from `FEATURE_FLAGS`, a JSON object of key → bool over the defaults: the environment locally; in AWS the SSM SecureString `/{platform}/{stage}/control-plane/FEATURE_FLAGS` (created as `{}` by `bootstrap-params.sh`, injected like the other secrets) which the control plane re-reads every 60 s, so `bootstrap-params.sh set FEATURE_FLAGS` flips a flag without a restart or deploy. The provider is the SDK's in-memory one seeded from that object, unless `OFREP_URL` is set: then the [OFREP](https://openfeature.dev/specification/appendix-c) provider (`github.com/open-feature/go-sdk-contrib/providers/ofrep`, the OpenFeature Remote Evaluation Protocol) sends every evaluation to that server, so a toggle there applies on the next request with no polling and no cache; `OFREP_HEADERS` (`key=value,key=value`) rides on each request for an API key or, for Flipt, `X-Flipt-Namespace`. Locally that server is [Flipt](https://flipt.io) (`docker-compose.yml`: a single container with the UI at http://localhost:8081, SQLite in a volume, seeded from `dev/flags.yaml`), and the control plane is none the wiser about which one it is: in production `OFREP_URL` can point at any OFREP server (Flipt, flagd, GO Feature Flag) or, because every call site goes through the OpenFeature client, any other OpenFeature provider (LaunchDarkly, Flagsmith, ...) can replace either by changing `features.Init` alone. If the OFREP server cannot be reached at startup the in-memory provider is installed and a warning says so, so `FEATURE_FLAGS` remains the fallback. Evaluation carries the caller's user and workspace ids as the OpenFeature targeting key and attributes (`features.Context`), unused by the in-memory provider but ready for per-workspace rollouts. `GET /api/v1/meta` returns the global evaluation under `features`; `GET /api/v1/me` returns it evaluated for the user and their current workspace.

## Observability

The control plane is instrumented with OpenTelemetry, so one production
issue can be followed from the browser click through the API, the database,
AWS and the deploy worker. The backend is the platform's own by default:
**OpenObserve** in the `telemetry` stack (one Fargate task, data in S3,
metadata in the platform Postgres, no collector in between; see
`infra/README.md`), read at `telemetry.{BASE_DOMAIN}`; a hosted backend can
take its place with `OTEL_ENDPOINT`. Everything is off until an OTLP
endpoint is configured; the instrumentation stays in place and costs nothing
against the no-op providers.

**What is traced.** Every inbound request (`otelhttp`; the span is named
after the route pattern, `GET /api/v1/apps/{name}`, carries `http.route`,
and the user id, workspace id and app slug once the middleware knows them;
`/healthz` and `/readyz` are skipped). Every outbound call: GitHub, Stripe,
Slack and the browser-trace forwarder over `otelhttp`, Dex over `otelgrpc`,
every AWS SDK call over `otelaws`, every Postgres query over `otelpgx` (the
control plane's pool, the admin connections `provision` opens, and the
Database tab's console connection, the last without the statement text). The
deploy worker makes one `deploy.step` span per tick per deployment (app,
deployment number, phase `build.start` / `build.poll` / `rollout.start` /
`rollout.poll`, outcome), each linked to a span context derived from the
deployment id, so a backend's "linked spans" view lists a deployment end to
end without the control plane storing a trace id; `codebuild.StartBuild` and
`notify.slack` spans carry the app and deployment. The background loops are
spans too: `dbguard.tick`, `domains.tick`, `billing.meter`, `SetupPooler`,
`EnsureAuth`.

**Logs.** The root `slog` handler fans out to stdout (JSON, as before) and
to the OTel log bridge. A line written inside a span carries `trace_id` and
`span_id` on stdout and arrives correlated in the backend. Every traced
response also carries the trace id in an `X-Trace-Id` header, so a support
ticket can quote it and the whole request can be pulled up.

**Metrics.** `http.server.request.duration` from `otelhttp`, Go runtime
metrics, pgx pool metrics, and the control plane's own: `deployments.active`
(gauge), `deploy.step.duration` (histogram: the worker's own time per step,
by phase and outcome), `deployment.duration` (histogram: push-to-live, from
queued to live or failed, by `app.runtime`, `deploy.trigger` and
`deploy.outcome`), `deployment.build.phase.duration` (histogram: CodeBuild's
time folded into `machine`, `setup`, `build`, `after`, by `app.runtime`),
`dbguard.incidents` (counter by kind), `billing.gate.blocked` (counter by
reason). The same numbers ride on the `deploy.step` spans
(`build.phase.*.seconds` on the build's last poll,
`deployment.seconds_since_queued` and `deployment.outcome` on the step that
ends it) and on the `build succeeded` / `deployment live` / `deployment
failed` log records, which the log bridge exports with their trace ids. So
"how long do static deploys take" is one histogram query, and "why was
this one slow" is one trace.

**Browser.** The UI posts OTLP/JSON traces to the same-origin
`POST /otel/v1/traces` (signed-in session required, 1 MB per batch,
OTLP/JSON only). The control plane forwards the batch unchanged to
`{OTEL_EXPORTER_OTLP_ENDPOINT}/v1/traces` with the configured headers, after
setting `service.name` to `{platform}-web` on every resource, so browser
spans are never mistaken for the control plane's and the ingestion key never
reaches the browser. With telemetry off the batch is dropped with `204`.

**Configuration** is the standard OTel environment, set by the control-plane
stack: `OTEL_EXPORTER_OTLP_ENDPOINT` (the telemetry stack's in-VPC URL,
`http://openobserve.{platform}-{stage}.local:5080/api/default`, or the
`OTEL_ENDPOINT` deploy variable; empty means off), `OTEL_EXPORTER_OTLP_HEADERS`
(with the telemetry stack, set by the control plane at boot to basic auth
with the root login it issues into `/{platform}/{stage}/telemetry/root-password`;
with a hosted backend, the SecureString under
`/{platform}/{stage}/control-plane/`, `key=value` pairs; SigNoz cloud wants
`signoz-ingestion-key=<key>`), `OTEL_SERVICE_NAME` (overrides the
default `{platform}-control-plane`), `OTEL_TRACES_SAMPLER` and
`OTEL_TRACES_SAMPLER_ARG` (default parent-based, ratio 1.0: every trace is
kept in the sandbox; `parentbased_traceidratio` with `0.1` for a busy
production). The resource carries `service.version` (`IMAGE_TAG`, the commit
sha) and `deployment.environment` (the stage). Propagation is W3C
`traceparent` plus `baggage`.

| Backend | `OTEL_ENDPOINT` | Headers |
|---|---|---|
| The telemetry stack (OpenObserve, default) | set by the stacks | set by the control plane at boot (basic auth) |
| SigNoz cloud | `https://ingest.<region>.signoz.cloud:443` | `signoz-ingestion-key=<key>` |
| Self-hosted SigNoz | `http://<otel-collector>:4318` | none |
| Jaeger (v2, OTLP built in) | `http://<jaeger>:4318` | none (Jaeger keeps traces only; metrics and logs are refused and dropped) |

The telemetry stack is bootstrapped the way the pooler is: its two
parameters exist as placeholders, the control plane fills them in at boot
(`telemetry.EnsureRootPassword` before its own exporters start,
`deploy.SetupTelemetryStore` once the admin connection exists: a
`{platform}_telemetry` login and database on the platform Postgres), and
the OpenObserve task reads them as ECS secrets, which is why that stack
deploys after the control plane.

**Customer apps** are not instrumented by the platform. A future
`app-telemetry` feature flag would inject `OTEL_EXPORTER_OTLP_ENDPOINT`,
`OTEL_EXPORTER_OTLP_HEADERS` and `OTEL_SERVICE_NAME={slug}` into app tasks
(the headers as an SSM secret under the app prefix), so an app that already
uses an OTel SDK reports to the platform's backend; nothing else changes for
apps that do not.

## Per-app stack (template contract)

One stack named `{platform}-app-{slug}`, owned by the control plane, containing:

- Security group: ingress only from the ALB security group on the app port; egress all (NAT).
- Task role: no permissions by default. With the storage add-on, read/write on the app's own bucket only. (Secrets are fetched by the execution role, not the task role.)
- Execution role: ECR pull, CloudWatch logs, and the same SSM read (for `secrets:` injection).
- Task definition: Fargate, ARM64, `cpu`/`memory` from the app with server-side ceilings (max 1024 / 2048), non-root user expected from the image, read-only root filesystem where the builder allows, `PORT=8080`.
- Service: desired count from the app (max 2), capacity provider strategy from the tier (`FARGATE_SPOT` for standard, `FARGATE` for reliable; job schedules follow it), rolling deploy, circuit breaker with rollback, ECS Exec disabled by default.
- Target group with `/` health check (path configurable) and a host-header listener rule on the platform's HTTPS listener. Rule priorities are allocated from a counter held by the control plane. When the app requires sign-in, the rule gets an `authenticate-oidc` action in front of the forward, pointed at Dex; the client secret is a `{{resolve:secretsmanager:...}}` dynamic reference, so it never lands in the template.
- Log group `/ecs/{platform}/{slug}` with 14-day retention.
- A job app is headless: no target group, no listener rule, service desired count 0; only the task definition the schedule starts from.
- With jobs: one scheduler role (`ecs:RunTask` on this task definition in this cluster, `iam:PassRole` on its two roles) and one `AWS::Scheduler::Schedule` per job, UTC, no retries, Spot, in the app's security group, task group `job:{name}` so the control plane can tell job tasks from service tasks.

## Control plane IAM

The control plane task role is the widest role in the account, so it is
enumerated rather than wildcarded:

- `cloudformation:*` on stacks matching `{platform}-app-*`.
- `ecr:CreateRepository`, `ecr:DeleteRepository`, `ecr:Describe*`, `ecr:List*` on `{platform}/*`.
- `codebuild:StartBuild`, `codebuild:BatchGetBuilds`, `codebuild:StopBuild` on the build project.
- `ssm:PutParameter`, `ssm:DeleteParameter`, `ssm:GetParametersByPath` on `/{platform}/{stage}/apps/*`, `/{platform}/{stage}/workspaces/*` and `/{platform}/{stage}/pooler/*`; `ssm:PutParameter` on the five GitHub App names under `/{platform}/{stage}/control-plane/` (what `/setup/github` writes).
- `logs:GetLogEvents`, `logs:FilterLogEvents` on `/ecs/{platform}/*`; `logs:StartQuery` on the flow and DNS query log groups only.
- `iam:PassRole` restricted to roles created by `{platform}-app-*` stacks.
- `ecs:DescribeServices`, `ecs:DescribeTasks`, `ecs:ListTasks`, `ecs:UpdateService` on the cluster; `ecs:RunTask` on `{platform}-app-*` task definitions in the cluster, `ecs:StopTask` on its tasks, and `iam:PassRole` on `{platform}-app-*` roles to ECS (jobs: "run now" and the time limit).
- Custom domains: `acm:RequestCertificate` on `*` only when the request carries the `platform` tag (`aws:RequestTag/platform`); `acm:DescribeCertificate`, `acm:DeleteCertificate`, `acm:AddTagsToCertificate` on `*` only for certificates tagged `platform={platform}` (`aws:ResourceTag/platform`), so the wildcard certificate and anything else in the account are out of reach; `elasticloadbalancing:AddListenerCertificates`, `RemoveListenerCertificates`, `DescribeListenerCertificates` on the shared HTTPS listener only. AWS quotas that apply: 25 certificates per listener (default, raisable) and 5 hostnames per rule condition (fixed; the platform address plus 4 custom domains).
- Secrets Manager read of the RDS admin secret (for provisioning app databases).

## Guardrails (non-negotiable)

- Secrets exist only in SSM SecureString. No `.env` files, no values in the DB, no values in logs.
- Every image is Trivy-scanned, and every finding is shown on the deployment in plain words with the command that fixes it. HIGH/CRITICAL vulnerabilities (with a fix available) in the app's code, its dependencies or the OS packages **warn** by default; secrets in the app's files **block** by default. Each class is configurable per workspace (`PATCH /api/v1/workspace`), so blocking a customer's deployment is their decision, not ours. A warned class leaves the deployment live with its findings attached; a blocking class fails the build, and a workspace admin can override one blocked deployment — the same commit is built again with that class demoted for that build alone, audited as `scan.override`. Findings inside the builder's toolchain layers and the base image's SSH host keys are reported in the build log but never block, since users cannot fix them. There is no platform-wide allow list: which findings block is a workspace's own policy, and the one exception it can make is that per-deployment override.
- With the `app-sign-in-gating` flag on, every web app requires sign-in. A member can turn it on, never off; making an app public is a workspace admin action and is audited. With the flag off (the default) every app is public, and apps gated earlier become public on their next deployment (listed in a warning at boot).
- Nothing deploys from a repository outside the workspace's GitHub App installations. The customer chooses those repositories on GitHub when installing the App; a repository no installation of the workspace can see is refused at planning and at creation with a plain message that says to add it on GitHub.
- Every request acts in exactly one workspace, and the app it names must belong to it; there is no cross-workspace read except for operators, through `/api/v1/operator/*`.
- Defaults 256 CPU / 512 MiB / 1 replica; ceilings 1024 / 2048 / 2.
- Every app database comes with fixed limits Postgres enforces on the role (10 connections, 30 s statements, 60 s idle-in-transaction, 5 s lock wait, 8 MB `work_mem`, 512 MB temp disk, no parallel workers) and 2 GB of storage. Every app database lives on the one instance, so the guard covers what those cannot: two minutes at 25% of the server's CPU (or 60% of its disk reads, or every connection in use) is a **notice** to the owner, at most one per ten minutes; five minutes at 40% / 80%, or the third notice in an hour, is a **cooldown** (one connection, sessions ended, an hour, then limits restored on a timer); the third cooldown in a day is a **suspension** (no connections until an operator lifts it from the Operator page). A database at its cap turns **read-only** (new sessions default to read-only transactions; the console's write mode still works so the owner can remove data) and writable again once under it, with one warning a day from 80%. Every step is audited (`db.notice`, `db.cooldown`, `db.suspend`, `db.lift`, `db.readonly`, `db.writable`, `db.size_warning`), posted to Slack, and explained to the owner in the same plain English (the numbers, the longest statement, what to look for). Owner-facing text describes what the database comes with; it never mentions another app. Incidents are kept seven days. `DB_VCPUS` (default 2) tells the guard how many cores the instance has.
- Nothing in the account has a public IP except the ALB and NAT. RDS lives in isolated subnets.
- Egress only via NAT. Ingress only via the ALB over HTTPS.
- CloudWatch logs with fixed retention. ALB access logs to S3 (ingress evidence). VPC flow logs and DNS query logs for 90 days (egress evidence), surfaced per app on the Egress tab.
- Every user action lands in `audit_log` with its workspace; only operator actions with no workspace (the operator flag, an installation attached to a workspace) have none. SQL console statement text is kept for 90 days and then redacted from the row (the SHA-256 of the statement stays).
- App storage buckets are versioned; a deleted or overwritten object can be recovered for 30 days.
- Rolling deploys keep the current task running until the new one is healthy (control plane, Dex, and every app).
- The production-readiness review and what is still open live in `docs/PRODUCTION-READINESS.md`.
- The UI labels the stage ("sandbox" chip in the top bar). The "not for production data" banner was removed on 2026-09-02 pending a production-readiness review of the account.

## Naming

| Thing | Pattern |
|---|---|
| Core stacks | `{platform}-{stage}-{network,platform,edge,data,bastion,control-plane,build}` |
| App slug | `{name}-{4 random base-36 chars}`, at most 40 characters; unique across the platform |
| App stack | `{platform}-app-{slug}` |
| ECR repo | `{platform}/{slug}` |
| Log group | `/ecs/{platform}/{slug}` |
| SSM app prefix | `/{platform}/{stage}/apps/{slug}/` |
| SSM workspace prefix | `/{platform}/{stage}/workspaces/{workspaceId}/` |
| SSM control-plane prefix | `/{platform}/{stage}/control-plane/` |
| Stripe keys | `/{platform}/{stage}/control-plane/STRIPE_SECRET_KEY`, `.../STRIPE_PUBLISHABLE_KEY` (SecureString; `PLACEHOLDER` means billing is off) |
| Price settings | `PRICE_STANDARD_256_USD`, `PRICE_STANDARD_512_USD`, `PRICE_STANDARD_1024_USD`, `PRICE_RELIABLE_256_USD`, `PRICE_RELIABLE_512_USD`, `PRICE_RELIABLE_1024_USD`, `BILLING_MINIMUM_USD` (plain env, passed through by the control-plane stack when set) |
| SSM Dex prefix | `/{platform}/{stage}/dex/` |
| Hostname | `{slug}.{baseDomain}`; control plane at `{platform}.{baseDomain}` |
| App DB / role | `app_{slug_with_underscores}` |
| GitHub App | `{platform}-{stage}` |
| CI role | `GitHubActions-{platform}-{stage}` |
| App stack role | `{platform}-{stage}-app-stack-role` |
| Dex client | `{platform}-apps` |
| In-container variables | `{PLATFORM}_APP`, `{PLATFORM}_URL` (the slug upper-cased: `AIRSTRIP_APP`) |
| Repo settings file | `{platform}.json`, schema at `/{platform}.schema.json` |
| Pooler login | `{platform}_pooler` |
| Workspace slug | from the name or the GitHub login, deduplicated with `-2`, `-3`, ... |

`{platform}` is `PLATFORM_NAME` (default `airstrip`), `{stage}` is `STAGE`
(default `sandbox`), so the defaults give `airstrip-sandbox-network`,
`/airstrip/sandbox/apps/...` and so on. `PLATFORM_NAME` and `PRODUCT_NAME` are
the only places the name lives, besides the Go module path; the CI workflows
read them from the `PLATFORM` / `PRODUCT_NAME` repository variables (same
defaults) and the Makefiles from `PLATFORM`.

## Deploying the platform itself

`.github/workflows/deploy.yml` runs on push to `main`: it builds the root
`Dockerfile` (UI + API in one distroless image) and pushes it to
`{platform}/control-plane` first, along with the `dex/` and `pooler/` images; then, if `infra/` or `builder/` changed, runs
`cdk deploy --all` with that image tag, otherwise registers a new task
definition and rolls the service directly. First-time order of operations is in `infra/README.md`.

## Things needed from the account owner before first deploy

- The AWS account id and a local profile for it (`AWS_PROFILE`; the Makefile default is `default`).
- CDK bootstrap in that account and region.
- A domain for `BASE_DOMAIN` and two plain DNS records at its provider: the ACM validation CNAME (the deploy pauses on it), then the wildcard CNAME `*.{BASE_DOMAIN}` to the ALB.
- The GitHub logins that should run the platform (`OPERATOR_GITHUB_LOGINS`) and, for CI, the owner and name of this repository (`GITHUB_ORG`, `GITHUB_REPO`).
- The GitHub App is created from `/setup/github` after the first deploy; it is both the repository reader and the sign-in provider, so nothing else is needed for people to sign in.
- Only for apps that require sign-in from their visitors: a Google OAuth client with one authorized redirect URI, `https://dex.{BASE_DOMAIN}/callback` (the Dex broker, used by every gated app).
