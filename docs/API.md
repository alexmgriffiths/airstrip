# Control plane HTTP API

Base path `/api/v1`. JSON in, JSON out. Errors are `{"error": "message"}`
with an appropriate status. Authentication is a session cookie set by the
Google SSO flow; every `/api/v1/*` route except `meta` requires it and returns
`401` otherwise. Times are RFC 3339 UTC.

Authorization: a `member` sees and manages only apps they own. An `admin`
sees everything and can change roles. Routes marked **admin** need that role.

## Auth

| Method | Path | Purpose |
|---|---|---|
| GET | `/auth/login` | Redirect to Google. Optional `?next=/path`. |
| GET | `/auth/callback` | OAuth return. Sets the cookie, redirects to `next` or `/`. |
| POST | `/auth/logout` | Clears the cookie. `204`. |
| GET | `/api/v1/me` | `User` or `401`. |

```ts
type User = { id: string; email: string; name: string; role: "member" | "admin" };
```

## Meta

`GET /api/v1/meta` (no auth):

```ts
type Meta = {
  platform: string;          // "runway"
  stage: string;             // "sandbox"
  baseDomain: string;        // "sandbox.fufild.com"
  githubOrg: string;         // "fufild"
  githubAppConfigured: boolean;   // app id + key present
  githubInstallUrl: string;  // where to install the app on the org, "" if unknown
  authGating: boolean;       // apps can require sign-in
  authRedirectUri: string;   // the Dex broker callback; register once in the Google OAuth client
};
```

## Repos

`GET /api/v1/repos` lists repositories the GitHub App installation can see in
the org, most recently pushed first.

```ts
type Repo = {
  id: number;
  fullName: string;          // "fufild/some-app"
  name: string;
  private: boolean;
  defaultBranch: string;
  pushedAt: string;
  appName: string | null;    // set if this repo already backs an app
  allowed: boolean;          // matches the admin allowlist; only allowed repos can be deployed
};
```

`POST /api/v1/repos/{repoId}/request` with `{ "note": "what it is for" }`
asks the admins to allow a repository that no rule matches: an
`allowlist.request` audit row, and a Slack post when a webhook is
configured. `204`; `409` if the repository is already deployable.

### Allowlist policy

- Nothing deploys unless a rule allows its repository. An empty list allows nothing.
- The rule is checked when an app is created **and at the start of every
  deployment** (push, deploy now, rollback, a settings redeploy). Removing a
  rule stops the apps behind it on their next deployment: the deployment is
  recorded as failed with the reason, audited as `deploy.blocked`, and the
  Slack card says so.
- Prefer exact names (`org/name`) for one-offs and a naming prefix
  (`sandbox-*`) for the standing policy. `*` is accepted but flagged.
- Members who pick a repository that is not allowed can ask from the wizard;
  the request lands on the Admin page (and in Slack) with a one-click "Allow".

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
  headSha: string;
  headMessage: string;
  config: RunwayConfig | null; // the repo's runway.json, read and validated; see docs/RUNWAY_JSON.md
};

type RunwayConfig = {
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
  name: string;              // DNS label, immutable
  url: string;               // https://{name}.{baseDomain}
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
  cpu: 256 | 512 | 1024;
  memoryMb: number;          // 512..2048
  replicas: 0 | 1 | 2;
  hasDatabase: boolean;
  hasCache: boolean;         // Redis sidecar in the task, REDIS_URL=redis://localhost:6379
  requireAuth: boolean;      // ALB requires a fufild.com Google sign-in (via the Dex OIDC broker) before forwarding
  hasStorage: boolean;       // private S3 bucket; S3_BUCKET and S3_REGION injected
  storageRetentionDays: number; // 30 | 90 | 365 | 0 (forever)
  storageBucket?: string;
  kind: "web" | "job";       // job: no address; the start command runs on a schedule and exits
  job?: CronJob;             // job apps only: the schedule, as the reserved job "run"
  managedByConfig: string[]; // settings the repo's runway.json owns and re-applies on every deployment
  hasIcon: boolean;          // the repo's favicon was found at the last build; GET /api/v1/apps/{name}/icon serves it
  status: "new" | "active" | "deleting";
  createdAt: string;
  updatedAt: string;
  latestDeployment: Deployment | null;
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
  imageUri: string;          // "" until the build pushed
  scanPassed: boolean | null;
  scanFindings: ScanFinding[]; // what the scan reported; [] for a clean scan
  scanSummary: string;       // one plain-words line about the scan; "" when there is nothing to say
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
  allowed: boolean;          // an admin allowed this id; reported, did not block
  advice: string;            // plain words, `code` spans in backticks
};
```

The security scan blocks a build on any HIGH or CRITICAL vulnerability with
a fix available in the app's own code, dependencies or OS packages, and on
any secret in its files. Findings are read back from the build log and kept
on the deployment. An admin can allow a vulnerability id (never a secret)
under **Allowed vulnerabilities** below; the next build reports it instead
of stopping.

| Method | Path | Body / Notes |
|---|---|---|
| GET | `/api/v1/apps` | `App[]`. Members get their own, admins get all. |
| POST | `/api/v1/apps` | `CreateApp` below → `201 App`. Provisions ECR, SSM prefix, optional database, and enqueues the first deployment. |
| GET | `/api/v1/apps/{name}` | `App` |
| PATCH | `/api/v1/apps/{name}` | Any subset of `rootDir, builder, buildCommand, startCommand, outputDir, port, healthPath, cpu, memoryMb, replicas, requireAuth`. Returns `App`. A change to `requireAuth`, `replicas`, `cpu` or `memoryMb` redeploys the live image by itself so it takes effect now (zero instances stops the app); the rest apply on the next deployment. `requireAuth: false` (making the app public) is `403` unless the caller is an admin; it is audited as `app.public`. |
| DELETE | `/api/v1/apps/{name}` | `202`. Deletes the stack, ECR repo, SSM prefix, and database. |
| POST | `/api/v1/apps/{name}/deploy` | Deploy the current head of the default branch → `202 Deployment`. If that commit was already built and pushed, the build is skipped (`buildStatus: "skipped"`) and the rollout reuses the image. |
| GET | `/api/v1/apps/{name}/deployments` | `Deployment[]`, newest first. |
| GET | `/api/v1/apps/{name}/deployments/{number}` | `Deployment` |
| POST | `/api/v1/apps/{name}/deployments/{number}/rollback` | Redeploys that deployment's image → `202 Deployment`. Only for deployments with `imageUri`. |
| POST | `/api/v1/apps/{name}/deployments/{number}/cancel` | Stops a deployment in progress → `202 Deployment`, marked failed with "Cancelled by …". A running build is stopped; a first creation has its half-made stack deleted; an update is rolled back by CloudFormation while the previous version keeps serving. `409` if it already finished. Audited as `deploy.cancel`. |
| GET | `/api/v1/apps/{name}/deployments/{number}/logs` | `LogLines` from the build. |
| GET | `/api/v1/apps/{name}/logs?limit=200&since=` | `LogLines` from the running containers. `since` is RFC 3339. |
| GET | `/api/v1/apps/{name}/env` | `EnvVar[]` (keys only, never values). |
| PUT | `/api/v1/apps/{name}/env` | `{ "vars": { "KEY": "value", ... } }` → `EnvVar[]`. Upserts. Values go straight to SSM. |
| DELETE | `/api/v1/apps/{name}/env/{key}` | `204` |
| POST | `/api/v1/apps/{name}/database` | Provisions a database + role, sets `DATABASE_URL` → `{ "provisioned": true }`. Idempotent. |
| POST | `/api/v1/apps/{name}/storage` | `{ "retentionDays": 30 \| 90 \| 365 \| 0 }` adds a private bucket (or changes retention) and redeploys → `App`. |
| DELETE | `/api/v1/apps/{name}/storage` | Removes it; the bucket is deleted unless retention was forever → `App`. |
| POST | `/api/v1/apps/{name}/cache` | Adds a Redis sidecar to the task and redeploys → `App`. |
| DELETE | `/api/v1/apps/{name}/cache` | Removes it and redeploys → `App`. |
| GET | `/api/v1/apps/{name}/audit` | `AuditEvent[]`, newest first. |
| POST | `/api/v1/apps/{name}/cache/flush` | Empties Redis by restarting the app with the same image → `202 Deployment`. `409` without Redis. |

### Jobs

Two kinds of app. A **web** app is always on behind the shared ALB. A **job**
app (`kind: "job"`) has no address and no always-on task: its start command
(or the image's default) runs on a schedule and exits. Its schedule is the
reserved job `run`, edited through the job routes below (`PATCH .../jobs/run`);
it cannot be deleted, only paused. A web app can carry extra jobs as well.

A job runs a command inside the app's own image on a schedule, as a one-off
ECS task started by EventBridge Scheduler: same image, variables, database
and roles as the service, nothing shared with it. Schedules are rendered into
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
| GET | `/api/v1/apps/{name}/metrics?range=1h\|6h\|24h\|7d` | `{ range, periodSeconds, start, end, series: { cpu, memory, requests, errors5xx }, deployments }`. `cpu`/`memory` are percent of the task's allocation (ECS averages); `requests`/`errors5xx` are ALB counts per bucket. Each series is `{ t, v }[]`; `deployments` marks when each rollout went live. |
| GET | `/api/v1/apps/{name}/egress?range=1h\|6h\|24h\|7d` | **admin**. `{ range, start, end, enabled, taskIps, hosts, connections }`: what the app's tasks looked up (`hosts: { name, queries, failed, lastSeen, addresses }[]`) and connected to outside the VPC (`connections: { address, port, protocol, host, bytes, flows, lastSeen }[]`), from the DNS query and VPC flow logs joined on the task addresses (`taskIps`). Paths inside HTTPS are not visible. Runs two Logs Insights queries, so allow several seconds. `enabled` is false when the log groups are not wired in. |
| PUT | `/api/v1/apps/{name}/notify` | `{ "on": false }` opts the app out of deploy notifications → `App`. |
| GET | `/api/v1/admin/notifications` | **admin**. `{ slackConfigured }`. The webhook itself is never returned. |
| PUT | `/api/v1/admin/notifications/slack` | **admin**. `{ "webhookUrl": "https://hooks.slack.com/…" }` stores it in SSM; `""` removes it. |
| POST | `/api/v1/admin/notifications/slack/test` | **admin**. Posts a hello → `204`; `409` when nothing is configured. |

Notifications go to one sandbox-wide Slack webhook on deployment started, live, failed and rolled back, as a card with the commit, phases and links. `App.notify` (default true) turns them off per app.

### Database tab

All require `hasDatabase`; `409` otherwise. The control plane connects with
the app's own role (its `DATABASE_URL`), so the viewer sees exactly what the
app sees. Cell values are always strings (Postgres text output) or `null`;
the type name says how to render them.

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
  name: string;              // ^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$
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
  requireAuth?: boolean;     // omitted: on whenever meta.authGating is true. true with authGating false: 503. false: 403 unless admin (audited as app.public). Ignored for job apps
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
  id: number; at: string; actorEmail: string; action: string; appName: string | null; detail: Record<string, unknown>;
};
```

## Admin

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/admin/users` | **admin**. `User[]` with `createdAt`, `lastSeen`. |
| PATCH | `/api/v1/admin/users/{id}` | **admin**. `{ "role": "member" \| "admin" }` |
| GET | `/api/v1/admin/audit?limit=200` | **admin**. `AuditEvent[]` across all apps. |
| GET | `/api/v1/admin/allowlist` | **admin**. `AllowRule[]`. |
| POST | `/api/v1/admin/allowlist` | **admin**. `{ "pattern": "sandbox-*", "note": "..." }` → `AllowRule[]`. Upserts. |
| DELETE | `/api/v1/admin/allowlist/{pattern}` | **admin**. `204`. |
| GET | `/api/v1/admin/allowlist/requests` | **admin**. `AllowRequest[]`: repositories people asked for in the last 30 days that no rule matches yet and nobody dismissed since, one per repository, newest first. |
| GET | `/api/v1/admin/scan-allowlist` | **admin**. `ScanAllow[]`. |
| POST | `/api/v1/admin/scan-allowlist` | **admin**. `{ "id": "CVE-2023-44270", "note": "why", "appName"?: string, "deployment"?: number }` → `ScanAllow[]`. Upserts; ids normalized. Audited as `scan.allow`. |
| DELETE | `/api/v1/admin/scan-allowlist/{id}` | **admin**. `204`. Audited as `scan.unallow`. |
| POST | `/api/v1/admin/allowlist/requests/dismiss` | **admin**. `{ "repo": "org/name" }` closes the request without allowing it → `204`. Audited as `allowlist.dismiss`; a newer request for the same repository shows again. |

```ts
// Shell-style glob matched case-insensitively against the repo name
// ("sandbox-*"), or against "org/name" when the pattern contains a slash.
type AllowRule = { pattern: string; note: string; addedBy: string; addedAt: string };
type AllowRequest = { repo: string; by: string; note: string; at: string; count: number };
type ScanAllow = { id: string; note: string; addedBy: string; addedAt: string };
type AllowRequest = { repo: string; by: string; note: string; at: string; count: number };
// A vulnerability id that no longer blocks builds, on any app.
type ScanAllow = { id: string; note: string; addedBy: string; addedAt: string };
```

Creating an app or fetching a plan for a repository that no rule matches
returns `403`.

## Webhooks and setup (not for the UI)

| Method | Path | Notes |
|---|---|---|
| POST | `/webhooks/github` | GitHub App deliveries. HMAC verified. |
| GET | `/setup/github` | **admin**. One-click GitHub App creation via manifest. |
| GET | `/setup/github/callback` | GitHub returns here after creation. |
| GET | `/healthz`, `/readyz` | Liveness and readiness. |

## Static UI

Anything not matched above is served from the built `web/` bundle with SPA
fallback to `index.html`.
