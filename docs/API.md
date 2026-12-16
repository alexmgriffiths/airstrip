# Control plane HTTP API

Base path `/api/v1`. JSON in, JSON out. Errors are `{"error": "message"}`
with an appropriate status. Authentication is a session cookie set by the
GitHub sign-in flow; every `/api/v1/*` route except `meta` and
`invites/{token}` requires it and returns `401` otherwise. Times are RFC 3339
UTC.

Authorization is by workspace. Every user belongs to one or more workspaces
with a role (`owner`, `admin`, `member`), and every session acts in one
**current workspace** (`User.workspace`). Every `/api/v1/apps*` and
`/api/v1/repos*` route is scoped to it: a member sees and manages every app
in the workspace, and an app in another workspace answers `404`. Routes
marked **admin** need `admin` or `owner` in the current workspace; **owner**
needs `owner`. A user acting in no workspace at all gets `403` on
workspace-scoped routes and can create or accept one. Separately, a user
with the `operator` flag runs the platform and uses `/api/v1/operator/*`.

## Auth

| Method | Path | Purpose |
|---|---|---|
| GET | `/auth/login` | Redirect to GitHub (the GitHub App's own OAuth client). Optional `?next=/path`. `503` until `/setup/github` has run. |
| GET | `/auth/callback` | OAuth return. Upserts the user by GitHub id (login, name, avatar, primary verified email), gives a first-time user a personal workspace named after their login, sets the cookie, redirects to `next` or `/`. |
| POST | `/auth/logout` | Clears the cookie. `204`. |
| GET | `/api/v1/me` | `User` or `401`. |

```ts
type User = {
  id: string; login: string; email: string; name: string; avatarUrl: string;
  operator: boolean;
  workspace: Workspace | null;   // the current workspace, with the caller's role in it
  features: Record<string, boolean>; // every feature flag, evaluated for this user and workspace
};
type Workspace = {
  id: string; slug: string; name: string;
  role: "owner" | "admin" | "member";
  createdAt: string;
  scanVulnerabilities: "warn" | "block"; // what the security scan does with each class of
  scanSecrets: "warn" | "block";         // finding: report it, or stop the deployment
};
```

## Workspaces

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/workspaces` | `Workspace[]` the caller belongs to, oldest membership first. |
| POST | `/api/v1/workspaces` | `{ "name": "Acme" }` → `201 Workspace`. Creates it with the caller as owner and switches the session into it. The slug is derived from the name and deduplicated (`acme`, `acme-2`, ...). Audited as `workspace.create`. |
| PUT | `/api/v1/me/workspace` | `{ "id": "..." }` switches the current workspace → `Workspace`; `404` unless the caller is a member. Re-issues the cookie. |
| PATCH | `/api/v1/workspace` | **admin**. Any subset of `{ name, scanVulnerabilities, scanSecrets }` → `Workspace`. `name` renames the workspace (audited as `workspace.rename`). `scanVulnerabilities` and `scanSecrets` are the security scan policy for the workspace's apps: `"warn"` reports findings of that class on the deployment and lets it go live, `"block"` stops the deployment. Anything else is `400`; a class not sent keeps its value. Defaults are `warn` for vulnerabilities and `block` for secrets. Audited as `workspace.scan_policy` with both values. |
| GET | `/api/v1/workspace/members` | `Member[]`. |
| PATCH | `/api/v1/workspace/members/{userId}` | **admin**. `{ "role": "owner" \| "admin" \| "member" }` → `Member[]`. Granting or taking away `owner` needs **owner**. This is how ownership is handed over: an owner promotes somebody else to `owner`, then demotes themselves — allowed as long as one owner remains. Demoting the only owner is `409`. Audited as `member.role`. |
| DELETE | `/api/v1/workspace/members/{userId}` | **owner**, or a member removing themselves (leaving). `204`. The last owner may leave: the longest-standing admin (else the longest-standing member) becomes owner in their place, audited as `workspace.owner_promoted`. Only the last person in the workspace is refused (`409`) — delete the workspace instead. Audited as `member.remove` / `member.leave`. |
| DELETE | `/api/v1/workspace` | **owner**. Deletes the current workspace and everything that belongs to it: memberships, invitations, the GitHub App installations it attached, its billing row and metered usage. `409 { error }` while it still has apps ("Delete its apps first"). → `200 { deleted: string, workspaceId: string }`, where `workspaceId` is the workspace the caller is switched into (`""` when they have none left); the session cookie is re-issued. Audited as `workspace.deleted`. |
| DELETE | `/api/v1/me` | Closes the signed-in account: memberships go, workspaces that were theirs alone and empty go with it, a workspace they were the last owner of gets a new owner (`workspace.owner_promoted`), apps they owned move to somebody still in the workspace, and the session is cleared → `204`. `409 { error, workspaces: string[] }` while they are the only owner of a workspace that has apps and nobody else in it: "Transfer ownership or delete these workspaces first." Audited as `user.deleted`. |
| GET | `/api/v1/workspace/invites` | **admin**. `Invite[]`: open invitations (not accepted, not expired). Never carries the token. |
| POST | `/api/v1/workspace/invites` | **admin**. `{ "email": "...", "role"?: "admin" \| "member" \| "owner" }` (default `member`; `owner` needs **owner**) → `201 Invite` with `url`, the one-time link `PUBLIC_URL + "/invite/" + token`. The token is returned only here; only its hash is stored. Expires in 7 days. Audited as `invite.create`. |
| DELETE | `/api/v1/workspace/invites/{id}` | **admin**. Revokes it. `204`. Audited as `invite.revoke`. |
| GET | `/api/v1/invites/{token}` | No auth. `{ workspace: Workspace (no role), email, role, invitedBy, expiresAt }` for the invite page. `404` unknown, `410` accepted or expired. |
| POST | `/api/v1/invites/{token}/accept` | Joins the signed-in user to the workspace and switches the session into it → `Workspace`. The signed-in user's email must match the invitation, case-insensitively (`403`). A second accept is `410`. Someone already in the workspace keeps the higher of their role and the invited one. Audited as `invite.accept`. |
| GET | `/api/v1/workspace/audit?limit=200` | **admin**. `AuditEvent[]` for the workspace, newest first. |

```ts
type Member = { userId: string; login: string; email: string; name: string; avatarUrl: string; role: "owner" | "admin" | "member"; joinedAt: string };
type Invite = { id: string; email: string; role: string; invitedBy: string; createdAt: string; expiresAt: string; url?: string };
```

## Meta

`GET /api/v1/meta` (no auth):

```ts
type Meta = {
  platform: string;          // "airstrip" (PLATFORM_NAME)
  productName: string;       // "Airstrip" (PRODUCT_NAME), the display name
  stage: string;             // "sandbox"
  baseDomain: string;        // "airstrip.test"
  githubAppConfigured: boolean;   // app id + key present
  githubAppSlug: string;     // the App's slug on GitHub (github.com/apps/{slug}), "" if unknown
  githubInstallUrl: string;  // the App's public page (github.com/apps/{slug}), "" if unknown; a workspace installs it from GET /api/v1/workspace/github
  signInConfigured: boolean; // the App's OAuth client is present, so /auth/login works
  authGating: boolean;       // apps can require sign-in
  authRedirectUri: string;   // the Dex broker callback; register once in the Google OAuth client apps sign in through
  features: Record<string, boolean>; // every feature flag, evaluated globally (see ARCHITECTURE.md, Feature flags)
  limits: Record<"standard" | "reliable", TierLimits>; // what each tier allows (see Apps)
};
```

`limits` is the whole tier table, so the UI can show what an app could be
raised to before anyone changes anything. Nothing in it is raised by asking
us: a customer at a ceiling moves the app up a tier.

## Repos

`GET /api/v1/repos` lists repositories the current workspace's GitHub App
installations can see (the union, suspended installations skipped), most
recently pushed first. Every repository in that list is deployable.

```ts
type Repo = {
  id: number;
  fullName: string;          // "org/some-app"
  name: string;
  private: boolean;
  defaultBranch: string;
  pushedAt: string;
  appName: string | null;    // set if this repo already backs an app in the current workspace
  installationId: number;    // the workspace installation the repository is reached through
};
```

### Which repositories are deployable

The customer decides, on GitHub: the repositories they select when they
install the GitHub App (and change later under the installation's settings)
are exactly the ones Airstrip can plan and deploy. There is no separate
list to keep in the product.

`GET /api/v1/repos/{repoId}/plan` and `POST /api/v1/apps` accept any
repository one of the workspace's installations can see. A repository that
belongs to no installation of the caller's workspace is rejected with `403`
and "That repository is not one this workspace's GitHub App installation
can see. Add it on GitHub, then try again."

`GET /api/v1/repos/{repoId}/plan?rootDir=` runs framework detection against
the head of the default branch and returns the proposed build plan.

```ts
type Plan = {
  framework: string;         // "vite" | "next" | "node" | "python" | "go" | "static" | "dockerfile" | ...
  builder: "dockerfile" | "buildpacks" | "static";
  buildCommand: string;
  startCommand: string;
  outputDir: string;
  port: number;              // always 8080 for buildpack builds
  notes: string[];           // human-readable reasons for the choices
  runtime: "static" | "serverless" | "container";  // how the repository deploys, and why
  runtimeReason: string;
  staticMode: "spa" | "pages" | "";
  adapter: "" | "opennext" | "nitro";
  runtimes: { runtime, label, ok, reason? }[];
  headSha: string;
  headMessage: string;
  config: AirstripConfig | null; // the repo's airstrip.json, read and validated; see docs/AIRSTRIP_JSON.md
};

type AirstripConfig = {
  // Each key present only when the file set it and the value was valid.
  kind?: "web" | "job"; builder?: string; buildCommand?: string; outputDir?: string; startCommand?: string; port?: number; healthPath?: string;
  cpu?: number; memoryMb?: number; replicas?: number; requireSignIn?: boolean;
  database?: boolean; redis?: boolean; storage?: boolean; storageRetentionDays?: number;
  schedule?: string; timeoutMinutes?: number;
  jobs?: { name: string; schedule: string; command: string; timeoutMinutes?: number }[];
  applied: string[];   // plain-words list of what the file set
  warnings: string[];  // what it tried to set and could not
};
```

## Apps

```ts
type App = {
  id: string;
  workspaceId: string;
  name: string;              // display name, unique per workspace, immutable
  slug: string;              // infrastructure name: name + "-" + 4 random chars ("api-7f3k"); the hostname label, immutable, unique everywhere
  url: string;               // https://{slug}.{baseDomain}
  ownerId: string;
  ownerEmail: string;
  repoId: number;
  repoFullName: string;
  defaultBranch: string;
  rootDir: string;
  framework: string;
  builder: "dockerfile" | "buildpacks" | "static";
  buildCommand: string;
  startCommand: string;
  outputDir: string;
  port: number;
  healthPath: string;        // default "/"
  cpu: 256 | 512 | 1024 | 2048;   // within limits.cpuSizes
  memoryMb: number;          // within limits.cpuSizes[cpu]
  replicas: number;          // 0..limits.maxReplicas
  hasDatabase: boolean;
  hasCache: boolean;         // Redis sidecar in the task, REDIS_URL=redis://localhost:6379
  requireAuth: boolean;      // ALB requires a sign-in (via the Dex OIDC broker) before forwarding
  hasStorage: boolean;       // private S3 bucket; S3_BUCKET and S3_REGION injected
  storageRetentionDays: number; // 30 | 90 | 365 | 0 (forever)
  storageBucket?: string;
  kind: "web" | "job";       // job: no address; the start command runs on a schedule and exits
  job?: CronJob;             // job apps only: the schedule, as the reserved job "run"
  tier: "standard" | "reliable"; // standard (default) runs on Fargate Spot; reliable on on-demand Fargate, priced higher (see Billing)
  runtime: "static" | "serverless" | "container";  // how the app runs (docs/adr/0001); container unless the edge is deployed
  runtimeLabel: string;      // "Static site" | "Serverless" | "Container"
  detectedRuntime: string;   // what the last detection said the repository fits ("" before the first)
  runtimeReason: string;     // why, in plain words
  runtimeNotice: string;     // a banner not yet dismissed: a deployment moved the app to a container; "" when none
  runtimeNoticeAt: string | null;
  staticMode: "spa" | "pages" | "";
  runtimes: { runtime, label, ok, reason? }[];  // every runtime, with whether this app can run as it and why not
  managedByConfig: string[]; // settings the repo's airstrip.json owns and re-applies on every deployment
  hasIcon: boolean;          // the repo's favicon was found at the last build; GET /api/v1/apps/{name}/icon serves it
  status: "new" | "active" | "deleting";
  createdAt: string;
  updatedAt: string;
  latestDeployment: Deployment | null;
  database?: Database;       // only with hasDatabase
  limits: TierLimits;        // what this app's tier allows
};

// The ceilings one tier comes with. They scale with the tier, never with a
// conversation: where an app is at a ceiling, nextTier names the tier that
// raises it, and the error the API returns says so too.
type TierLimits = {
  tier: "standard" | "reliable";
  maxCpu: number;            // standard 1024, reliable 2048
  maxMemoryMb: number;       // standard 2048, reliable 4096
  maxReplicas: number;       // standard 2, reliable 4
  maxJobs: number;           // scheduled jobs per app: standard 10, reliable 20
  cpuSizes: Record<string, number[]>; // CPU units → the memory sizes allowed with them
  database: { connections: number; storageGb: number }; // standard 10 / 2, reliable 20 / 10
  nextTier: "reliable" | "";  // "" at the largest tier
};

// What the app's database comes with and where it stands with the guard.
type Database = {
  limits: {
    connections: number;     // the app tier's: 10 standard, 20 reliable
    storageGb: number;       // the app tier's: 2 standard, 10 reliable; at the cap the database turns read-only until it shrinks
    statementTimeout: string;  // "30s", Postgres duration strings
    idleTransaction: string;   // "60s"
    lockTimeout: string;       // "5s"
    workMem: string;           // "8MB"
    tempDisk: string;          // "512MB"
  };
  state: "ok" | "notice" | "cooldown" | "suspended";
  readOnly: boolean;         // at the storage cap
  until: string | null;      // when a notice, cooldown or suspension ends by itself
  reason: string;            // plain English with the numbers and a hint; "" when ok
  sizeBytes: number;
  measuredAt: string | null;
};

type Deployment = {
  id: string;
  appId: string;
  number: number;            // 1, 2, 3... per app
  commitSha: string;
  commitMessage: string;
  trigger: "push" | "manual" | "rollback";
  triggeredBy: string;       // email, or "github"
  status: "queued" | "building" | "deploying" | "live" | "failed" | "superseded";
  buildStatus: "pending" | "running" | "succeeded" | "failed" | "skipped";
  rolloutStatus: "pending" | "running" | "succeeded" | "failed" | "skipped";
  imageUri: string;          // "" until the build pushed; "" always for a static or serverless deployment
  artifact: string;          // static/serverless: the {slug}/{sha} prefix the build uploaded; "" for a container
  note: string;              // one line: what the build produced ("214 files · 3.1 MB"), or that it moved the app to a container and why
  scanPassed: boolean | null;
  scanFindings: ScanFinding[]; // what the scan reported; [] for a clean scan
  scanSummary: string;       // one plain-words line about the scan; "" when there is nothing to say
  scanBlocked: "vulnerabilities" | "secrets" | ""; // the class of finding the scan stopped this
                             // deployment on; "" when it did not stop it. The class an admin can
                             // override; secrets are named first when both classes stopped it
  stackEvent: string;        // last CloudFormation status reason, for display; the scan summary when the scan blocked the build
  startedAt: string;
  finishedAt: string | null;
};

// One finding from the image scan, with advice written for the person who
// pushed: which package, what to update to, and the command to run.
type ScanFinding = {
  kind: "vuln" | "secret";
  id: string;                // "CVE-2023-44270", "GHSA-…", or a secret rule id like "aws-access-key-id"
  package: string;           // vuln only
  path: string;              // package file, base image, or the source file holding the secret
  installed: string; fixed: string;   // vuln only; fixed may list several versions
  severity: "HIGH" | "CRITICAL";
  title: string; url: string;
  line: number;              // secrets: line in path
  advice: string;            // plain words, `code` spans in backticks
};
```

The security scan reports every HIGH or CRITICAL vulnerability with a fix
available in the app's own code, dependencies or OS packages, and every
secret in its files. Whether a class of finding stops the deployment is the
workspace's own setting (`scanVulnerabilities`, `scanSecrets` on `Workspace`,
`warn` and `block` respectively by default): a warned class is reported on
the deployment, which goes live with the findings attached; a blocking class
fails the build, and `scanBlocked` names it. Findings are read back from the
build log and kept on the deployment either way. There is no platform-wide
allow list: the only way past a blocking class is the workspace's own
setting or the per-deployment override below.

| Method | Path | Body / Notes |
|---|---|---|
| GET | `/api/v1/apps` | `App[]` in the current workspace. |
| POST | `/api/v1/apps` | `CreateApp` below (plus optional `tier`) → `201 App` in the current workspace. Picks the slug, provisions ECR, SSM prefix, optional database, and enqueues the first deployment. `409` if the name or the repository is already used in the workspace. `402 { error, reason }` when the workspace's billing gate blocks (see Billing). |
| GET | `/api/v1/apps/{name}` | `App` |
| PATCH | `/api/v1/apps/{name}` | Any subset of `rootDir, builder, buildCommand, startCommand, outputDir, port, healthPath, cpu, memoryMb, replicas, requireAuth, tier`. Returns `App`. A change to `requireAuth`, `replicas`, `cpu`, `memoryMb` or `tier` redeploys the live image by itself so it takes effect now (zero instances stops the app); the rest apply on the next deployment. `requireAuth: false` (making the app public) is `403` unless the caller is a workspace admin; it is audited as `app.public`. A `tier` other than `standard` or `reliable` is `400`. Sizing above what the tier allows is `400` naming the tier that allows more; moving down a tier is refused the same way while the app is sized (or has more scheduled jobs) above the lower tier's ceiling. |
| DELETE | `/api/v1/apps/{name}` | `202`. Deletes the stack, ECR repo, SSM prefix, and database. |
| POST | `/api/v1/apps/{name}/deploy` | Deploy the current head of the default branch → `202 Deployment`. If that commit was already built and pushed, the build is skipped (`buildStatus: "skipped"`) and the rollout reuses the image. `402 { error, reason }` when the billing gate blocks. |
| GET | `/api/v1/apps/{name}/deployments` | `Deployment[]`, newest first. |
| GET | `/api/v1/apps/{name}/deployments/{number}` | `Deployment` |
| POST | `/api/v1/apps/{name}/deployments/{number}/rollback` | Redeploys that deployment's image or files → `202 Deployment`. Only for deployments with `imageUri` or `artifact`; across a runtime change the commit is built again. |
| POST | `/api/v1/apps/{name}/runtime-notice/dismiss` | Clears `runtimeNotice` (the banner after a deployment moved the app to a container) → `App`. Audited as `runtime.notice_dismissed`. |
| POST | `/api/v1/apps/{name}/deployments/{number}/override` | **admin**. Deploy this commit anyway: builds the same commit again with the class in `scanBlocked` demoted to a warning **for that build only** → `202 Deployment`. `403` for a member, `409` when `scanBlocked` is `""` (the scan did not stop that deployment). It does not change the workspace's setting, and nothing about the finding is remembered past this build. Secrets can be overridden: this is the "deploy anyway" the product needs. When both classes stopped the deployment, the rebuild names the other one and needs its own override. Audited as `scan.override` with `{ number, target, classes }`. |
| POST | `/api/v1/apps/{name}/deployments/{number}/cancel` | Stops a deployment in progress → `202 Deployment`, marked failed with "Cancelled by …". A running build is stopped; a first creation has its half-made stack deleted; an update is rolled back by CloudFormation while the previous version keeps serving. `409` if it already finished. Audited as `deploy.cancel`. |
| GET | `/api/v1/apps/{name}/deployments/{number}/logs` | `LogLines` from the build. |
| GET | `/api/v1/apps/{name}/logs?limit=200&since=` | `LogLines` from the running containers. `since` is RFC 3339. |
| GET | `/api/v1/apps/{name}/env` | `EnvVar[]` (keys only, never values). |
| PUT | `/api/v1/apps/{name}/env` | `{ "vars": { "KEY": "value", ... } }` → `EnvVar[]`. Upserts. Values go straight to SSM. |
| DELETE | `/api/v1/apps/{name}/env/{key}` | `204` |
| POST | `/api/v1/apps/{name}/database` | Provisions a database + role with the app tier's limits, sets `DATABASE_URL` → `{ "provisioned": true }`. Idempotent. |
| POST | `/api/v1/apps/{name}/database/resume` | **admin**. Ends a cooldown or a suspension now → `200 Database`. Once every 24 hours per app: a second attempt inside the window is `429 { error, retryAt }` with a `Retry-After` header. `409` when the database is running normally, or when the app has no database. Audited as `db.resume` with the actor. |
| POST | `/api/v1/apps/{name}/storage` | `{ "retentionDays": 30 \| 90 \| 365 \| 0 }` adds a private bucket (or changes retention) and redeploys → `App`. |
| DELETE | `/api/v1/apps/{name}/storage` | Removes it; the bucket is deleted unless retention was forever → `App`. |
| POST | `/api/v1/apps/{name}/cache` | Adds a Redis sidecar to the task and redeploys → `App`. |
| DELETE | `/api/v1/apps/{name}/cache` | Removes it and redeploys → `App`. |
| GET | `/api/v1/apps/{name}/audit` | `AuditEvent[]`, newest first. |
| POST | `/api/v1/apps/{name}/cache/flush` | Empties Redis by restarting the app with the same image → `202 Deployment`. `409` without Redis. |

### Jobs

Two kinds of app. A **web** app is always on behind the platform's load balancer. A **job**
app (`kind: "job"`) has no address and no always-on task: its start command
(or the image's default) runs on a schedule and exits. Its schedule is the
reserved job `run`, edited through the job routes below (`PATCH .../jobs/run`);
it cannot be deleted, only paused. A web app can carry extra jobs as well.

A job runs a command inside the app's own image on a schedule, as a one-off
ECS task started by EventBridge Scheduler: same image, variables, database
and roles as the service, nothing in common with it. Schedules are rendered into
the app's stack, so a change redeploys the app with its live image (no
rebuild). The control plane records every run and stops one that outlives
its time limit.

```ts
type CronJob = {
  name: string;              // lowercase, digits, dashes, up to 20 chars; unique per app
  schedule: string;          // as typed: "every 15 minutes", "every weekday at 09:00", "0 9 * * 1-5", rate(...) or cron(...)
  scheduleExpression: string;// EventBridge form, e.g. "cron(0 9 ? * MON-FRI *)"
  scheduleText: string;      // "every weekday at 09:00 UTC"
  command: string;           // run with sh -c in buildpack images; split into argv for Dockerfile images
  timeoutMinutes: number;    // 1..360, default 60
  enabled: boolean;
  createdBy: string; createdAt: string; updatedAt: string;
};
type CronRun = {
  taskId: string;            // ECS task id; its output is GET .../logs?task={taskId}
  job: string;
  trigger: "schedule" | "manual";
  triggeredBy: string;       // email for manual runs, "scheduler" otherwise
  status: "running" | "succeeded" | "failed" | "timed_out" | "stopped";
  exitCode: number | null;
  reason: string;
  startedAt: string; stoppedAt: string | null;
};
```

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/apps/{name}/jobs` | `CronJob[]` |
| POST | `/api/v1/apps/{name}/jobs` | `{ name, schedule, command, timeoutMinutes? }` → `201 CronJob`. Up to 10 per app. Shortest interval is every 5 minutes. `400` with a plain-English reason for a bad name, schedule or command. |
| PATCH | `/api/v1/apps/{name}/jobs/{job}` | Any subset of `schedule, command, timeoutMinutes, enabled` → `CronJob`. |
| DELETE | `/api/v1/apps/{name}/jobs/{job}` | `204`. Past runs stay. |
| POST | `/api/v1/apps/{name}/jobs/{job}/run` | Starts one run now → `202 CronRun`. `400` before the first deployment. |
| GET | `/api/v1/apps/{name}/jobs/runs?limit=50` | `CronRun[]`, newest first, kept 30 days. |
| GET | `/api/v1/apps/{name}/logs?task={taskId}` | `LogLines`: everything one task wrote, oldest first. |

### Metrics and notifications

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/apps/{name}/metrics?range=1h\|6h\|24h\|7d` | `{ range, periodSeconds, start, end, runtime, series, deployments }`. Every runtime has `requests`, `errors5xx` (counts per bucket) and `latency` (ms). A container adds `cpu` and `memory` (percent of the task, ECS averages); serverless adds `concurrency` (copies running at once); a static site adds `bytes` and `cacheHits`, from the edge's access log. Each series is `{ t, v }[]`; `deployments` marks when each deployment went live. |
| GET | `/api/v1/apps/{name}/egress?range=1h\|6h\|24h\|7d` | **admin** (moderation evidence). `{ range, start, end, enabled, taskIps, hosts, connections }`: what the app's tasks looked up (`hosts: { name, queries, failed, lastSeen, addresses }[]`) and connected to outside the VPC (`connections: { address, port, protocol, host, bytes, flows, lastSeen }[]`), from the DNS query and VPC flow logs joined on the task addresses (`taskIps`). Paths inside HTTPS are not visible. Runs two Logs Insights queries, so allow several seconds. `enabled` is false when the log groups are not wired in. |
| PUT | `/api/v1/apps/{name}/notify` | `{ "on": false }` opts the app out of deploy notifications → `App`. |
| GET | `/api/v1/workspace/notifications` | **admin**. `{ slackConfigured }` for the current workspace. The webhook itself is never returned. |
| PUT | `/api/v1/workspace/notifications/slack` | **admin**. `{ "webhookUrl": "https://hooks.slack.com/…" }` stores it in SSM under the workspace; `""` removes it. Audited as `notifications.slack`. |
| POST | `/api/v1/workspace/notifications/slack/test` | **admin**. Posts a hello → `204`; `409` when nothing is configured. |

Notifications go to the workspace's Slack webhook on deployment started, live, failed and rolled back, as a card with the commit, phases and links. `App.notify` (default true) turns them off per app.

### Domains

A custom domain is a hostname of the customer's own that routes to a web app,
next to its `{slug}.{baseDomain}` address. The customer creates one CNAME
pointing the domain at that address; once it resolves there, the edge issues
the certificate on its own (the certificate authority allows 72 hours). The
one record is listed under `records`. The domain goes `pending` → `issuing`
(waiting for the CNAME) → `active`, or `failed` with `message` saying why.
Static, serverless and container apps all take custom domains.

```ts
type DomainRecord = {
  type: "CNAME";
  name: string;              // create this name at the DNS provider...
  value: string;             // ...pointing at this value
  purpose: "route" | "certificate";
};
type AppDomain = {
  domain: string;            // lowercase hostname, e.g. "www.example.com"
  status: "pending" | "issuing" | "active" | "failed";
  records: DomainRecord[];
  message: string;           // why it failed (or what is being retried); "" otherwise
  createdAt: string;
  activatedAt: string | null;
};
```

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/apps/{name}/domains` | `AppDomain[]`, oldest first. |
| POST | `/api/v1/apps/{name}/domains` | Workspace admins. `{ domain }` → `201 AppDomain`. Up to 4 per app. `400` with a plain-English reason for a bad hostname (wildcards, anything under the platform's base domain, a job app) or when the app is at its limit; `409` when the hostname is already routed to an app; `402 { error, reason }` when the workspace's billing state blocks it. |
| DELETE | `/api/v1/apps/{name}/domains/{domain}` | Workspace admins. Removes the domain from the edge, stops routing it → `204`. |

### Database tab

All require `hasDatabase`; `409` otherwise. The control plane connects with
the app's own role (its `DATABASE_URL`), so the viewer sees exactly what the
app sees. Cell values are always strings (Postgres text output) or `null`;
the type name says how to render them.

Every database comes with the limits in `App.database.limits`, and the
control plane watches how much of the server each one uses (see the guard
under Operator below). While `App.database.state` is `suspended` the role has
no connections and every route here answers `409` with "The database is
suspended. Ask the Airstrip team to lift it." During a `cooldown` the role has
one connection; if the app holds it, these routes answer `409` with a plain
reason instead of a `502`. A `readOnly` database still accepts the console's
`write: true` statements (the console opens a READ WRITE transaction), so
the owner can remove data to get under the cap.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/apps/{name}/db/tables` | `Table[]` with columns. Row counts are planner estimates. |
| GET | `/api/v1/apps/{name}/db/tables/{table}/rows?limit=50&offset=0&sort=col&dir=asc` | `{ table: Table, result: Result, offset }`. `{table}` is `schema.name` or just `name` (public). Max 500 rows. |
| POST | `/api/v1/apps/{name}/db/query` | `{ "sql": "...", "write": false }` → `Result`. One statement. Read only unless `write`; 5 s statement timeout; 500 rows. Every run lands in the audit log as `db.query` or `db.write` with the statement text (`sql`, kept 90 days, then replaced by `sqlRedacted: true`) and its hash (`sqlSha256`, kept). Errors are `400` with the Postgres message. |

```ts
type Column = { name: string; type: string; nullable: boolean; primaryKey: boolean };
type Table = { schema: string; name: string; rows: number; sizeBytes: number; columns: Column[] };
type Result = {
  columns: { name: string; type: string }[];
  rows: (string | null)[][];
  rowCount: number;        // rows returned, or rows affected for a non-SELECT
  truncated: boolean;      // hit the 500-row cap
  command: string;         // "SELECT", "UPDATE", ...
  durationMs: number;
};
```

### Storage tab

All require `hasStorage`; `409` otherwise. Listing, folders and deletes go
through the control plane. Downloads and uploads use presigned URLs: the
control plane checks ownership, then signs a URL bound to one bucket, one
key and one method with its own credentials, expiring in minutes. The bytes
go browser ↔ S3 directly, which is why app buckets carry a CORS rule for the
control plane's origin.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/apps/{name}/storage/objects?prefix=&token=` | Delimiter listing: `{ bucket, prefix, prefixes: string[], objects: Object[], nextToken }`. 200 per page. |
| GET | `/api/v1/apps/{name}/storage/object?key=` | `Object` with `contentType` (a HEAD). |
| POST | `/api/v1/apps/{name}/storage/presign` | `{ key, method: "GET" \| "PUT", contentType?, size? }` → `{ url, method, expiresAt }`. GET lasts 5 min and forces a download; PUT lasts 2 min and must be sent with the same `Content-Type`. Audited as `storage.download` / `storage.upload`. |
| POST | `/api/v1/apps/{name}/storage/folders` | `{ "prefix": "uploads/2026" }` creates the zero-byte `uploads/2026/` key → `201`. |
| POST | `/api/v1/apps/{name}/storage/delete` | `{ "keys": [...] }` (max 1000). A key ending in `/` deletes everything under it → `{ deleted }`. Audited with the count and up to 20 keys. |

```ts
type Object = { key: string; size: number; lastModified: string; etag: string; contentType?: string };
```

```ts
type CreateApp = {
  name: string;              // ^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$; the slug is derived from it
  repoId: number;
  rootDir?: string;
  builder: "dockerfile" | "buildpacks" | "static";
  buildCommand?: string;
  startCommand?: string;
  outputDir?: string;
  port?: number;
  healthPath?: string;
  cpu?: 256 | 512 | 1024;
  memoryMb?: number;
  replicas?: 0 | 1 | 2;
  wantDatabase?: boolean;
  requireAuth?: boolean;     // omitted: on whenever meta.authGating is true. true with authGating false: 503. false: 403 unless workspace admin (audited as app.public). Ignored for job apps. With the app-sign-in-gating feature flag off (meta.features), forced to false with no error and no audit
  kind?: "web" | "job";     // default web
  schedule?: string;         // required for job: "every 15 minutes", "0 9 * * 1-5", rate(...) or cron(...)
  timeoutMinutes?: number;   // job apps: default 60, max 360
  wantCache?: boolean;       // Redis sidecar from the start
  wantStorage?: boolean; storageRetentionDays?: 0 | 30 | 90 | 365;
  jobs?: { name: string; schedule: string; command: string; timeoutMinutes?: number }[]; // web apps: created before the first deployment
};

type EnvVar = { key: string; updatedBy: string; updatedAt: string };

type LogLines = { lines: { ts: string; message: string }[]; nextSince: string | null };

type AuditEvent = {
  id: number; at: string; workspaceId: string; actorEmail: string; action: string; appName: string | null; detail: Record<string, unknown>;
};
```

## Workspace settings

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/workspace/github` | **admin**. `WorkspaceGitHub`: the App, a signed link that installs it for this workspace (valid one hour), the installations attached, and the unattached ones the caller may claim. |
| POST | `/api/v1/workspace/github/{id}/claim` | **admin**. Attaches an unattached installation to this workspace → `200 GitHubInstallation`. The caller must administer the GitHub account it sits on, re-checked against GitHub at the moment of the claim: `403` otherwise, `409` when another workspace already has it, `502` when GitHub will not answer. Audited as `github.claimed`. |
| DELETE | `/api/v1/workspace/github/{id}` | **admin**. Detaches the installation from the workspace → `204`. `409 { error, apps: string[] }` while apps in the workspace deploy through it; `404` for an installation of another workspace. Audited as `github.detached`. |

```ts
type WorkspaceGitHub = {
  appSlug: string;           // "" until the App exists
  installUrl: string;        // github.com/apps/{slug}/installations/new?state=..., "" until the App exists
  installations: GitHubInstallation[];
  claimable: Claimable[];    // unattached installations the caller administers on GitHub
};
// An installation nobody has attached that this person may attach here:
// either it sits on their own GitHub account, or they are an admin of the
// organization it sits on (checked through the App's installation API).
type Claimable = { id: number; account: string; accountType: "Organization" | "User"; installedAt: string };
type GitHubInstallation = {
  id: number;                // GitHub's installation id
  account: string;           // the organization or user the App is installed on
  accountType: "Organization" | "User";
  repos: number;             // repositories visible through it (0 when suspended or unreachable)
  installedAt: string;
  suspended: boolean;        // the account suspended the App; its repositories are not listed
};
```

Installing: the UI sends an admin to `installUrl`. After they install (or
update) the App, GitHub returns them to the App's setup URL
(`/setup/github/installed`), which records the installation for the
workspace named in the signed state (audited as `github.installed`) and
lands them on `/workspace#github`. A bad or expired state lands there too,
with nothing attached: the installation webhook creates the row unattached.
An unattached installation is not stuck — it shows up in `claimable` for
anyone who administers that GitHub account, and `POST
/api/v1/workspace/github/{id}/claim` attaches it. The operator route stays
as the fallback for the ones nobody can claim (an account whose membership
GitHub will not confirm, for one).

```ts
// Shell-style glob matched case-insensitively against the repo name
// ("sandbox-*"), or against "org/name" when the pattern contains a slash.
type AllowRule = { pattern: string; note: string; addedBy: string; addedAt: string };
type AllowRequest = { repo: string; by: string; note: string; at: string; count: number };
```

Creating an app or fetching a plan for a repository that no rule matches
returns `403`.

### Billing

A workspace pays by card, held by Stripe; the control plane keeps only the
customer id and what the Billing page shows. Applied CPU, memory and replica
allocations accrue per second in a durable ledger. The draft $20 active-month
minimum includes $20 of compute credit. Overages default off; enabling them
uses the workspace's chosen cap. Recorded monetary or included-allowance limits
block admission and pause running workloads. Failed payments suspend immediately;
successful payment resumes the applied release when no other restriction remains.
When it is not configured (no Stripe keys on the
deployment), `configured` is `false`, `status` is `ok`, and nothing is
blocked.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/workspace/billing` | `Billing` for the current workspace. Every member. |
| POST | `/api/v1/workspace/billing/setup-intent` | **admin**. Creates the Stripe customer for the workspace if needed (named after the workspace, `metadata.workspace_id`), then a SetupIntent (`usage: off_session`, card only) → `{ clientSecret }` for Stripe.js. `409` when billing is not configured. |
| POST | `/api/v1/workspace/billing/payment-method` | **admin**. `{ "paymentMethodId": "pm_…" }` (the method Stripe.js confirmed) attaches it to the customer as the default and stores brand, last four and expiry → `Billing`. `400` with Stripe's own message when Stripe refuses; `409` when billing is not configured. Audited as `billing.card_added`. |
| PUT | `/api/v1/workspace/billing/cap` | **admin**. `{ "capUSD": 25 }` sets the monthly spending cap, from the contract minimum through `10000`, else `400` → `Billing`. Used when overages are enabled. Audited as `billing.cap_changed`. |
| PUT | `/api/v1/workspace/billing/overages` | **admin**. `{ "allowOverages": true }` → `Billing`. Required boolean; defaults off. Applies prospectively, preserving previously authorized charges and separate included-allowance ceilings. |
| POST | `/api/v1/workspace/billing/resume` | **admin**. Resume the applied release only after payment, spending, allowance and reporting checks pass. |
| POST | `/api/v1/workspace/billing/cancel` | **admin**. Persist cancellation and pause workloads; accrued charges remain payable and data is retained. |
| POST | `/webhooks/stripe` | Signed Stripe invoice events; idempotent payment failure, collection and recovery reconciliation. |

```ts
type Billing = {
  configured: boolean;       // Stripe keys are set on this deployment; false means the gate is off
  status: "ok" | "no_card" | "capped" | "exempt" | "payment_failed" | "cancelled" | "allowance" | "usage_stale";
  paymentMethod: { brand: string; last4: string; expMonth: number; expYear: number } | null;
  capUSD: number;            // default 25
  minimumUSD: number;        // active-month minimum and included credit; draft default 20
  monthToDateUSD: number;    // authorized usage plus any active-month minimum adjustment
  usageUSD: number;          // raw priced usage before authorization protection
  allowOverages: boolean;    // false by default
  collectionEnabled: boolean;
  suspendedReason?: string;
  allowances: Record<string, number>; // fixed included provider quantities per UTC month
  usage: { metric: string; quantity: number; amountUSD: number; unpriced: boolean }[];
  freshness: { source: string; observedUntil: string | null; checkedAt: string | null; status: string }[];
  invoices: { id: string; periodStart: string; periodEnd: string; amountCents: number; status: string; hostedURL?: string }[];
  publishableKey: string;    // Stripe publishable key for Stripe.js; "" when not configured
};
```

Prices are monthly USD per always-on task (730 task-hours), by tier and CPU
size; defaults are Standard 7 / 15 / 30 and Reliable 25 / 50 / 100 for
256 / 512 / 1024 CPU units, so an hour costs `monthly / 730`. Larger CPU sizes
scale the 1024 rate. Memory beyond 2 MiB per CPU unit adds a surcharge; see
[the draft contract](PAID-BILLING-CONTRACT.md) for included provider categories,
event-time authorization and remaining launch conditions. The gate's
answer on `POST /api/v1/apps` and `POST /api/v1/apps/{name}/deploy` is
`402 { "error": string, "reason": string }` with the message
to show. A push that arrives while the workspace is blocked is recorded as
a failed deployment whose message is the gate's, so the person who pushed
sees why nothing happened (audited as `deploy.push_blocked`).

## Operator

Routes for the people who run the platform (`User.operator`). Everything
here is `403` for anyone else.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/operator/users` | `OperatorUser[]`. |
| PATCH | `/api/v1/operator/users/{id}` | `{ "operator": true \| false }` → `OperatorUser`. You cannot remove your own flag (`400`). Audited as `user.operator`. |
| GET | `/api/v1/operator/workspaces` | `(Workspace & { members: number; apps: number; billingExempt: boolean })[]`, without `role`. |
| PUT | `/api/v1/operator/workspaces/{id}/billing` | `{ "exempt": true \| false }` → that workspace's `Billing`. An exempt workspace is never blocked by the billing gate (no card needed, no cap). `404` for an unknown workspace. Audited as `billing.exempt` in the workspace. |
| GET | `/api/v1/operator/audit?limit=200` | `AuditEvent[]` across every workspace, including platform-level rows (`workspaceId: ""`). |
| GET | `/api/v1/operator/github/installations` | `OperatorInstallation[]`: every installation of the App, attached or not. |
| PUT | `/api/v1/operator/github/installations/{id}` | `{ "workspaceId": string }` attaches (or moves) an installation → `OperatorInstallation`. `404` for an unknown installation or workspace. Audited as `github.installed` in that workspace. |
| GET | `/api/v1/operator/database` | `OperatorDatabase`: the platform's Postgres instance and every app database as the guard last saw them (it reads the instance every 30 s). `enabled` is false without an admin database connection. |
| POST | `/api/v1/operator/database/{slug}/lift` | Restores the app database's standard limits and sets its state to `ok`, whatever rung it was on → `204`. Apps are addressed by `slug` here since operators work across workspaces. `409` when the app has no database; `404` for an unknown slug. Audited as `db.lift` with the operator as actor. |
| POST | `/api/v1/operator/database/{slug}/cooldown` | One connection for an hour → `204`. Same errors. Audited as `db.cooldown`. |
| POST | `/api/v1/operator/database/{slug}/suspend` | No connections for 24 hours → `204`. It lifts by itself at the end, and a workspace admin can end it sooner with `POST /api/v1/apps/{name}/database/resume`. Same errors. Audited as `db.suspend`. |

```ts
type OperatorUser = { id: string; login: string; email: string; name: string; avatarUrl: string; operator: boolean; createdAt: string; lastSeen: string };
type OperatorInstallation = {
  id: number; account: string; accountType: "Organization" | "User"; accountId: number;
  installedAt: string; suspended: boolean;
  workspaceId: string; workspaceName: string;   // "" while unattached
};
```

```ts
type OperatorDatabase = {
  enabled: boolean;
  instance: {
    maxConnections: number;  // the server's max_connections
    connections: number;     // client backends right now, every database
    cpuPercent: number | null;     // null in this phase
    storageBytes: number;    // every database on the instance
    allocatedBytes: number | null; // null in this phase
    sampledAt: string | null;      // null before the first reading
  };
  apps: {
    name: string; slug: string; workspaceId: string; ownerEmail: string;
    backends: number; limit: number;   // connections in use, and what the database comes with
    activeShare: number;     // 0..1, the app's share of the server's CPU over the last reading
    sizeBytes: number;
    state: "ok" | "notice" | "cooldown" | "suspended";
    readOnly: boolean; until: string | null;   // when the rung expires by itself
    incidents24h: number;    // notices, cooldowns, suspensions and size events in the last day
  }[];
  limits: Database["limits"];   // the standard tier's, as the instance-wide baseline
};
```

The guard climbs three rungs on its own and audits each (`db.notice`,
`db.cooldown`, `db.suspend`, actor `system`), posts a card to the
workspace's Slack channel, and writes the same plain-English reason the
owner sees on `App.database.reason`: a **notice** after two minutes at 25%
of the server's CPU (or 60% of its disk reads, or every connection in use),
at most one per ten minutes; a **cooldown** (one connection for an hour,
`db.lift` with `{"by":"timer"}` when it ends) after five minutes at 40% or
80%, or on the third notice in an hour; a **suspension** (no connections for
24 hours, then `db.lift` with `{"by":"timer"}`) on the third cooldown in a
day. No rung waits on the platform operator: each one expires, and a
workspace admin ends a cooldown or a suspension early with
`POST /api/v1/apps/{name}/database/resume`, once a day per app
(`db.resume`, with the admin as actor). Separately, a
database at its storage cap turns read-only (`db.readonly`) and writable
again below it (`db.writable`), with one warning a day from 80%.

## Webhooks and setup (not for the UI)

| Method | Path | Notes |
|---|---|---|
| POST | `/webhooks/github` | GitHub App deliveries. HMAC verified. `push` deploys; `installation` (created, deleted, suspend, unsuspend, new_permissions_accepted) and `installation_repositories` keep the installation registry current. |
| GET | `/setup/github` | Operators only once sign-in is configured; open before that (nobody can sign in yet, and this is what creates the App). One-click GitHub App creation via manifest: app id, private key, webhook secret and OAuth client land in SSM. `?org=NAME` creates the App on an organization instead of the operator's account. |
| GET | `/setup/github/callback` | GitHub returns here after creation. |
| GET | `/setup/github/installed` | The App's setup URL: GitHub returns here after an installation, with `installation_id`, `setup_action` and the workspace's signed `state`. Records the installation and redirects to `/workspace#github`. |
| GET | `/healthz`, `/readyz` | Liveness and readiness. |

## Static UI

Anything not matched above is served from the built `web/` bundle with SPA
fallback to `index.html`.
