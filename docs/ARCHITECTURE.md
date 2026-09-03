# Runway architecture

Runway is a self-hosted deploy platform for Fufild. It gives non-engineers the
Railway / Vercel / Cloudflare Pages experience, "connect a GitHub repo, get a
URL", while every workload runs in a dedicated sandbox AWS account that
infosec owns. The point is not to block vibe-coding. The point is that the
path of least resistance now lands inside the controls instead of around them.

## Decisions already made

| Topic | Decision |
|---|---|
| Name | `runway`. One constant (`infra/internal/config.PlatformName`) drives stack names, the SSM root, the cluster and the namespace. |
| Account | A dedicated sandbox AWS account. No VPC peering to any Fufild environment. |
| Stage | One stage, `sandbox`. Apps do not get uat/prod; the whole platform is the sandbox. |
| Network | New VPC `10.50.0.0/16` (non-overlapping with fufild `10.30/16` and the earlier lisic sandbox `10.40/16`). |
| Ingress | One shared internet-facing ALB. Wildcard ACM cert for `*.sandbox.fufild.com` requested by the `cert` stack (free, DNS-validated once in Cloudflare, auto-renewed), wildcard CNAME in Cloudflare. A new app needs zero DNS or cert work. |
| Onboarding | GitHub App installed on the `fufild` org. Users pick a repo in the UI; pushes to the default branch deploy automatically. Only repositories an admin has allowed can deploy (checked at creation and at the start of every deployment); anyone can ask for one from the wizard and the request reaches the admins in Slack and on the Admin page. |
| Builds | Cloud Native Buildpacks in CodeBuild: Heroku's builder for dynamic apps (it installs `node_modules` in place, which Next.js/Turbopack requires), Paketo for static sites (nginx via its web-servers buildpack). A repo `Dockerfile` is honored verbatim. Railpack and Nixpacks were rejected as Railway projects. |
| Deploy unit | One CloudFormation stack per app, synthesized by the control plane from a fixed template. Delete is one call and drift is visible. |
| Storage | Opt-in private S3 bucket per app in its own stack, public access blocked, versioned (old versions kept 30 days), `S3_BUCKET` injected, task role scoped to that bucket. Retention is per app: 30/90/365 days or keep forever; a kept-forever bucket survives app deletion. |
| Data | One shared Postgres. An app that asks for a database gets its own `DATABASE` and `ROLE`; the URL is written to SSM (`sslmode=require`, and the server refuses plaintext). Every build ships the AWS RDS certificate bundle at `/workspace/.runway/rds-global-bundle.pem`, and an app with a database gets `NODE_EXTRA_CA_CERTS` and `PGSSLROOTCERT` pointing at it, so Node's `pg`, which verifies the chain, connects without any app-side setting. A Dockerfile app decides its own layout: copy the source tree and set `NODE_EXTRA_CA_CERTS` yourself, or connect with `uselibpqcompat=true`. Redis is an opt-in sidecar inside the app's own task (`localhost:6379`, nothing shared, no persistence). |
| Secrets | Only SSM SecureString under `/runway/sandbox/apps/{app}/*`. The control plane never stores values, only key names and who changed them. Task roles can read only their own prefix. |
| Auth | Google SSO restricted to the `fufild.com` domain. `member` manages their own apps, `admin` sees everything. |
| App sign-in | Every web app requires a `fufild.com` Google sign-in before the ALB forwards to it (an `authenticate-oidc` listener action). It is on by default; making an app public is an admin action, audited as `app.public`, and `runway.json` can turn sign-in on but never off. The identity broker is self-hosted [Dex](https://dexidp.io), which federates to Google: Google registers exactly one redirect URI (Dex's `/callback`), and the control plane keeps Dex's single `runway-apps` OAuth client in sync with the app callbacks over Dex's gRPC API, so gating any app stays one-click. |
| Stack | Go control plane (`api/`), React + Vite UI with Storybook (`web/`), Go CDK for core infra (`infra/`), CodeBuild spec (`builder/`). |
| App kinds | Chosen in the wizard: a **website** (always on, gets an address) or a **scheduled job** (no address, no always-on task; its start command runs on a schedule and exits, the way a Railway service with a cron schedule does). A job app's schedule lives in the header and is edited there; it gets a Runs tab instead of Metrics. |
| Jobs | A command run inside the app's own image on a schedule, as a one-off task (EventBridge Scheduler → `ecs:RunTask` from the app's task definition, rendered into the app's stack). Same image, variables, database and roles as the service; nothing shared. The control plane records runs and stops one that outlives its limit. |
| Out of scope for v1 | Per-branch preview URLs, custom domains, autoscaling, multiple stages. |

## Components

```
                     ┌──────────────────────────────────────────────────────┐
  GitHub ──webhook──▶│  control plane (api/)  Go, Fargate, only thing with  │
  Google SSO ───────▶│  AWS creds. Serves web/ and the JSON API.            │
  browser ──────────▶│                                                      │
                     └───┬────────────────┬───────────────────┬─────────────┘
                         │ StartBuild     │ Create/UpdateStack │ PutParameter
                         ▼                ▼                    ▼
                    CodeBuild        CloudFormation           SSM
                    (builder/)       one stack per app     /runway/sandbox/apps/{app}/*
                         │                │
                         ▼                ▼
                       ECR ───────▶ ECS Fargate task ◀── ALB host rule {app}.sandbox.fufild.com
                    runway/{app}          │
                                          ▼
                                  shared Postgres (own DATABASE + ROLE per app)
```

### `infra/` — core stacks (CDK, Go)

Cloned from `lisic-infra`, renamed, and trimmed. Deployed once by an admin,
read-only to everything else. Publishes its outputs to SSM under
`/runway/sandbox/...` (see `infra/internal/outputs/ssm.go` for the contract).

| Stack | Contents |
|---|---|
| `runway-sandbox-network` | VPC 10.50.0.0/16, public / private / isolated subnets (ALB and RDS require two AZs; subnets are free), one NAT, free S3 gateway endpoint, VPC flow logs (all traffic) and Route 53 Resolver DNS query logs to CloudWatch for 90 days: the egress evidence behind each app's Egress tab. No interface endpoints: measured traffic was a few MB/day, cents via NAT versus ~$7/AZ/month each. |
| `runway-sandbox-platform` | ECS cluster `runway-sandbox` with Container Insights and FARGATE/FARGATE_SPOT capacity providers, Cloud Map namespace `runway-sandbox.local`. |
| `runway-sandbox-cert` | Wildcard ACM certificate, DNS-validated, retained on delete. |
| `runway-sandbox-edge` | Internet-facing ALB with deletion protection, HTTP→HTTPS redirect, HTTPS listener with the wildcard cert, TLS 1.3 policy, 404 default, access logs to S3 for 90 days. |
| `runway-sandbox-data` | Postgres 16 `t4g.micro`, Multi-AZ, in isolated subnets, encrypted, TLS required by the server, 14-day backups, final snapshot on delete, deletion protection, Postgres log exported to CloudWatch. Its security group has no rules of its own; consumers add ingress. |
| `runway-sandbox-billing` | The account's one cost alarm: a monthly budget (`BUDGET_MONTHLY_USD`, default 250) notifying an SNS topic at 50% and 80% of the line, when the forecast crosses it, and when actual spend does; `BUDGET_EMAILS` subscribe to the topic. |
| `runway-sandbox-bastion` | `t4g.micro` AL2023 reachable only through SSM Session Manager, plus an IAM group for developers who need a DB tunnel. |
| `runway-sandbox-oidc` | GitHub OIDC provider and `GitHubActions-runway-sandbox` role, trusted only by this repository's `main` branch. Used by `.github/workflows/deploy.yml`. |
| `runway-sandbox-build` | One CodeBuild project (privileged, medium) with `builder/buildspec.yml` inlined at synth time, a role that can push to `runway/*` in ECR and read build tokens under `/runway/sandbox/build/tokens/*`, a two-week log group, and the `runway/control-plane` ECR repo (here so the image can be pushed before the service exists). |
| `runway-sandbox-dex` | The self-hosted [Dex](https://dexidp.io) OIDC broker: a small Fargate service at `dex.sandbox.fufild.com` (listener rule priority 2) that federates to Google. It registers in Cloud Map so the control plane can reach its gRPC API in-VPC to manage the one `runway-apps` OAuth client; that API is plaintext and unauthenticated, so its security group admits only the control plane's task (app tasks in the same VPC cannot reach it). Its client secret is a retained Secrets Manager secret. Storage is in-memory; the control plane recreates the client on boot. The `runway/dex` ECR image is created and pushed by CI. |
| `runway-sandbox-control-plane` | Fargate service at `runway.sandbox.fufild.com` (listener rule priority 1), execution role that reads `/runway/sandbox/control-plane/*`, the enumerated task role below, and the `runway-sandbox-app-stack-role` CloudFormation service role that per-app stacks run under. Reads the Dex client secret from Secrets Manager and reaches Dex over gRPC. |

`infra/scripts/bootstrap-params.sh` creates the control plane's six SecureString parameters as placeholders and lets an admin set them.

### `api/` — control plane (Go)

Stdlib-only HTTP server. Packages:

| Package | Role |
|---|---|
| `config` | Env-driven configuration. Secrets arrive from SSM via ECS; locally from the shell. Fails fast in AWS if anything required is missing. |
| `httpserver` | Routes, middleware, `/healthz`, `/readyz`, `/webhooks/github`, `/api/v1/*`. |
| `ghapp` | GitHub App client: RS256 app JWTs, installation tokens, repo listing, branch heads, a contents-API snapshot for detection, webhook verification, and the manifest flow for one-click app creation. |
| `runwayconfig` | Reads a repository's `runway.json` (see `docs/RUNWAY_JSON.md`) and lays it over the detected plan; bad values become warnings, never a hard stop. Read at creation to pre-fill the wizard, and again on every build (`deploy.applyRepoConfig`) so the file owns whatever it mentions; the owned keys are stored on the app and shown in Settings. Never changes the kind, never removes data, skipped on rollbacks. |
| `detect` | Framework detection producing a build plan (builder, build command, start command, output dir, buildpack env). Mirrors Cloudflare Pages' preset picker. |
| `domain` | Core types: `User`, `App`, `Deployment`, `EnvVar`, resource ceilings. |
| `store` | pgx persistence with embedded SQL migrations; one method per query. |
| `auth` | Google OAuth 2.0 code flow, `hd` + email-suffix domain check, HMAC-signed session cookie, `RequireUser` / `RequireAdmin` middleware, `Sec-Fetch-Site` CSRF check. |
| `awsx` | Thin interfaces over SSM, CodeBuild, CloudFormation, ECR, CloudWatch Logs and Secrets Manager, so `deploy` is testable with fakes. |
| `stacktemplate` | Pure function from `Spec` to the per-app CloudFormation JSON. Deterministic, so an unchanged template means "restart only". |
| `provision` | Per-app `DATABASE` + `ROLE` on the shared Postgres, URL returned for SSM. |
| `schedule` | Turns "every 15 minutes" or a five-field cron line into an EventBridge expression and a sentence. |
| `egress` | Records each app's task addresses once a minute and builds the Egress tab: two Logs Insights queries (DNS query log, VPC flow log) joined on those addresses. |
| `deploy` | The state machine. `Service` methods are the commands (create, trigger, env, database, delete); `Run` is the worker that polls CodeBuild and CloudFormation every 10 s and advances each deployment one step. Resumable from the database after a restart. |

The deploy worker is covered by `internal/deploy/worker_test.go` with in-memory fakes: happy path, scan failure, rollback, push filtering, env-change redeploy, full deletion, and a headless job-app deploy. `internal/store/store_integration_test.go` runs every migration and the app/job/run/audit queries against a real Postgres when `RUNWAY_TEST_DATABASE_URL` is set:

```bash
docker run -d --name runway-test-pg -e POSTGRES_PASSWORD=test -e POSTGRES_DB=runway -p 55432:5432 postgres:16
RUNWAY_TEST_DATABASE_URL='postgres://postgres:test@localhost:55432/runway?sslmode=disable' go test ./internal/store/ -run Integration -v
```

The per-app CloudFormation templates can be checked against the resource schemas with cfn-lint: `CFN_LINT_OUT=/tmp/cfn go test ./internal/stacktemplate/ -run TestWriteForLint` writes three representative templates there (the fake `vpc-1` / `subnet-a` ids trip the id-pattern rules; everything else must be clean).

### `web/` — UI (React + Vite + TypeScript)

Single-page app served by the control plane from `STATIC_DIR` with SPA
fallback. Screens: sign in, apps board (card grid), new-app wizard (pick repo
→ configure from the detected plan → confirm → create), app detail with
Overview / Deployments / Logs / Jobs / Settings tabs (a job app gets Runs instead of Jobs and Metrics) (variables and add-ons are
settings sections) plus Database and Storage tabs while those add-ons are
attached, and an admin page (allowlist, users, audit). The Database tab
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
events (started, live, failed, rolled back) post to one sandbox-wide Slack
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
`pack build` (builders and run images from the ECR mirror `runway/mirror`,
refreshed weekly by `.github/workflows/mirror.yml`, so no build ever pulls
from Docker Hub and its anonymous rate limit), runs Trivy with HIGH/CRITICAL as a hard failure, and pushes to
ECR tagged with the commit sha. The control plane resolves the digest from
ECR afterwards. `local-build.sh` reproduces the build phase on a laptop.

The gate scans once to JSON, prints the table, then writes one
`RUNWAY_FINDING {json}` line per finding and one `RUNWAY_SCAN {totals}`
line; `TRIVY_ALLOW` (space-separated vulnerability ids from the control
plane) marks findings as allowed rather than blocking. The control plane
reads those lines back with a filtered CloudWatch query once the build ends.

## Flows

### Create an app

1. User signs in with Google; the email domain must match `fufild.com`.
2. UI lists repos the GitHub App installation can see in the `fufild` org.
3. User picks a repo and a name. Name becomes the DNS label and is immutable.
4. Control plane fetches the tree at the default branch, runs `detect`, and
   shows the plan. User can edit build command, start command, output dir,
   port, root dir, and toggle "add a Postgres database".
5. On create: ECR repo, SSM prefix, and (if requested) database and role are
   provisioned. The first deployment is enqueued for the branch head.

### Push to default branch

1. GitHub delivers `push`; signature is verified against the webhook secret.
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

## Per-app stack (template contract)

One stack named `runway-app-{name}`, owned by the control plane, containing:

- Security group: ingress only from the ALB security group on the app port; egress all (NAT).
- Task role: no permissions by default. With the storage add-on, read/write on the app's own bucket only. (Secrets are fetched by the execution role, not the task role.)
- Execution role: ECR pull, CloudWatch logs, and the same SSM read (for `secrets:` injection).
- Task definition: Fargate, ARM64, `cpu`/`memory` from the app with server-side ceilings (max 1024 / 2048), non-root user expected from the image, read-only root filesystem where the builder allows, `PORT=8080`.
- Service: desired count from the app (max 2), Fargate Spot via capacity provider strategy, rolling deploy, circuit breaker with rollback, ECS Exec disabled by default.
- Target group with `/` health check (path configurable) and a host-header listener rule on the shared HTTPS listener. Rule priorities are allocated from a counter held by the control plane. When the app requires sign-in, the rule gets an `authenticate-oidc` action in front of the forward, pointed at Dex; the client secret is a `{{resolve:secretsmanager:...}}` dynamic reference, so it never lands in the template.
- Log group `/ecs/runway/{name}` with 14-day retention.
- A job app is headless: no target group, no listener rule, service desired count 0; only the task definition the schedule starts from.
- With jobs: one scheduler role (`ecs:RunTask` on this task definition in this cluster, `iam:PassRole` on its two roles) and one `AWS::Scheduler::Schedule` per job, UTC, no retries, Spot, in the app's security group, task group `job:{name}` so the control plane can tell job tasks from service tasks.

## Control plane IAM

The control plane task role is the widest role in the account, so it is
enumerated rather than wildcarded:

- `cloudformation:*` on stacks matching `runway-app-*`.
- `ecr:CreateRepository`, `ecr:DeleteRepository`, `ecr:Describe*`, `ecr:List*` on `runway/*`.
- `codebuild:StartBuild`, `codebuild:BatchGetBuilds`, `codebuild:StopBuild` on the build project.
- `ssm:PutParameter`, `ssm:DeleteParameter`, `ssm:GetParametersByPath` on `/runway/sandbox/apps/*`; `ssm:GetParameter` on `/runway/sandbox/*`.
- `logs:GetLogEvents`, `logs:FilterLogEvents` on `/ecs/runway/*`; `logs:StartQuery` on the flow and DNS query log groups only.
- `iam:PassRole` restricted to roles created by `runway-app-*` stacks.
- `ecs:DescribeServices`, `ecs:DescribeTasks`, `ecs:ListTasks`, `ecs:UpdateService` on the cluster; `ecs:RunTask` on `runway-app-*` task definitions in the cluster, `ecs:StopTask` on its tasks, and `iam:PassRole` on `runway-app-*` roles to ECS (jobs: "run now" and the time limit).
- Secrets Manager read of the RDS admin secret (for provisioning app databases).

## Guardrails (non-negotiable)

- Secrets exist only in SSM SecureString. No `.env` files, no values in the DB, no values in logs.
- Every image is Trivy-scanned. HIGH/CRITICAL vulnerabilities (with a fix available) in the app's code, its dependencies or the OS packages, or any secret in the app's files, fail the deploy. Findings inside the builder's toolchain layers and the base image's SSH host keys are reported in the build log but do not block, since users cannot fix them. The gate writes each finding to the build log as a `RUNWAY_FINDING` line; the control plane reads them back (`internal/scan`), stores them on the deployment and explains each in plain words with the command to run. An admin can allow a vulnerability id on every app (Admin → Allowed vulnerabilities, or from the blocked deployment); the buildspec receives the list as `TRIVY_ALLOW` and reports those findings without blocking. Secrets can never be allowed.
- Every web app requires sign-in. A member can turn it on, never off; making an app public is an admin action and is audited.
- Nothing deploys unless the repository allowlist says so, at creation and at the start of every deployment; removing a rule stops the apps behind it, visibly.
- Defaults 256 CPU / 512 MiB / 1 replica; ceilings 1024 / 2048 / 2.
- Nothing in the account has a public IP except the ALB and NAT. RDS lives in isolated subnets.
- Egress only via NAT. Ingress only via the ALB over HTTPS.
- CloudWatch logs with fixed retention. ALB access logs to S3 (ingress evidence). VPC flow logs and DNS query logs for 90 days (egress evidence), surfaced per app on the Egress tab.
- Every user action lands in `audit_log`. SQL console statement text is kept for 90 days and then redacted from the row (the SHA-256 of the statement stays).
- App storage buckets are versioned; a deleted or overwritten object can be recovered for 30 days.
- Rolling deploys keep the current task running until the new one is healthy (control plane, Dex, and every app).
- The production-readiness review and what is still open live in `docs/PRODUCTION-READINESS.md`.
- The UI labels the stage ("sandbox" chip in the top bar). The "not for production data" banner was removed on 2026-09-02 pending a production-readiness review of the account.

## Naming

| Thing | Pattern |
|---|---|
| Core stacks | `runway-sandbox-{network,platform,edge,data,bastion,control-plane,build}` |
| App stack | `runway-app-{name}` |
| ECR repo | `runway/{name}` |
| Log group | `/ecs/runway/{name}` |
| SSM app prefix | `/runway/sandbox/apps/{name}/` |
| SSM control-plane prefix | `/runway/sandbox/control-plane/` |
| Hostname | `{name}.sandbox.fufild.com`; control plane at `runway.sandbox.fufild.com` |
| App DB / role | `app_{name_with_underscores}` |

## Deploying the platform itself

`.github/workflows/deploy.yml` runs on push to `main`: it builds the root
`Dockerfile` (UI + API in one distroless image) and pushes it to
`runway/control-plane` first; then, if `infra/` or `builder/` changed, runs
`cdk deploy --all` with that image tag, otherwise registers a new task
definition and rolls the service directly. First-time order of operations is in `infra/README.md`.

## Things needed from the account owner before first deploy

- Sandbox AWS account ID and a local profile for it (`fufildSandbox` is the Makefile default).
- CDK bootstrap in that account and region.
- Two Cloudflare records, DNS-only: the ACM validation CNAME (the deploy pauses on it), then the wildcard CNAME `*.sandbox.fufild.com` to the ALB.
- A GitHub App on the `fufild` org (a manifest for one-click creation is planned): app ID, private key, webhook secret.
- A Google OAuth client for the Fufild domain: client ID and secret. Two authorized redirect URIs: `https://runway.sandbox.fufild.com/auth/callback` (the control plane's own sign-in) and `https://dex.sandbox.fufild.com/callback` (the Dex broker, shared by every gated app).
- A GitHub OIDC role in the sandbox account for this repo's CI to deploy with, mirroring `GitHubActions-{stage}` in infra-core.
