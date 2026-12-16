# ADR 0001: A deployment model per framework

- **Status:** proposed, not started
- **Date:** 2026-09-05
- **Decider:** Alex (platform owner)
- **Supersedes:** the first draft of this ADR (2026-09-04), which put the
  buildpack image on Lambda and chose the runtime by scanning the source
  for behavior. Section 9 says what changed and why.
- **Related:** `docs/PRODUCT-GAPS.md` gaps 1, 3, 11 and the "structural
  risk" section.

---

## 0. Orientation, for a reader with no context

Airstrip is a self-hosted deploy platform ("connect a GitHub repo, get a
URL") that runs customer apps in one AWS account. Read
`docs/ARCHITECTURE.md` first. How a deploy works today, in one paragraph:

A push hits `POST /webhooks/github`. The control plane (`api/`, Go, one
Fargate service) creates a `deployments` row and starts a **CodeBuild**
build (`builder/buildspec.yml`) that clones the commit, builds an **OCI
image** with Cloud Native Buildpacks (or the repo's `Dockerfile`), runs
**Trivy**, and pushes to **ECR**. The control plane then renders a
**CloudFormation** stack per app (`api/internal/stacktemplate`) holding an
**ECS Fargate** service, a target group and a host-header rule on one
shared **ALB**, and polls until the rollout is healthy. Every app, whatever
it is, runs this way.

**The problem:** that is the right way to run a Go API or a queue consumer
and the wrong way to run a Vite site or a Next.js app, and the wrong way is
what a Vercel user judges the product on.

| Symptom | Cause |
|---|---|
| Deploys take ~5 minutes | Image build, image scan, image push, stack update, ECS rollout, health checks |
| Previews per pull request are unaffordable | Each is an always-on task (~$2.82/month idle) and an ALB listener rule (~100 per listener) |
| No free tier | Idle apps cost money |

---

## 1. Context

Vercel and Netlify are fast and give previews away because **they never
build an image and never run a container.** The framework's adapter turns
`next build` into a build output: static files, small zipped functions, and
a routing table. A deploy uploads the files, creates the functions and flips
a pointer at the edge. Nothing rolls out, so it is atomic, rollback is the
same pointer flipped back, and an idle deployment costs nothing.

They also **do not detect whether an app is compatible.** The adapter is
the contract: a framework either has one or it does not, and what the
adapter cannot express (websockets, a process that outlives a request) is
simply unsupported. There is no container fallback to choose between.

Railway builds images and runs containers, which is why it takes minutes
and why it can run anything.

Airstrip needs both, and the mistake to avoid is one mechanism pretending
to be both. Two facts make the split clean:

- **What an app is** is reliably known from `package.json`, which the
  control plane already reads at creation (`ghapp.SnapshotFor`). What an
  app *does* at runtime (streams, holds a socket, returns 2 MB) is not
  reliably knowable from source, in either direction.
- Every framework the Vercel audience uses either produces plain files
  (Vite, Astro, CRA, `next export`) or has a maintained AWS adapter that
  produces the Vercel shape on AWS: **OpenNext** for Next.js, Nitro's
  `aws-lambda` preset for Nuxt. Everything else is a server, and servers
  are what containers are for.

---

## 2. Decision

**An app gets one of three deployment models, chosen from the framework
detected in its repository, overridable in `airstrip.json` and Settings.
The models share nothing below the build trigger: each has its own build
path, its own deploy step and its own way of being served.**

| Model | Frameworks | Build produces | Deploy is | Served by |
|---|---|---|---|---|
| `static` | Vite, Create React App, Astro (no SSR adapter), plain `index.html`, Next.js with `output: "export"`, SvelteKit with `adapter-static`, Nuxt `generate` | A directory of files | Upload to S3 under `{slug}/{sha}/`, flip a pointer | CloudFront |
| `serverless` | Next.js (via OpenNext), Nuxt (via Nitro `aws-lambda`); others as their adapters mature | Static assets plus one or more **zipped** Lambda functions | Upload assets, `UpdateFunctionCode` (seconds for a zip), publish a version, move the alias, flip the pointer | CloudFront → S3 for assets, CloudFront → Lambda function URL for everything else |
| `container` | Dockerfile, Express, Fastify, Hono, Python, Go, Ruby, Remix, SvelteKit with `adapter-node`, Astro with `@astrojs/node`, anything unknown | An OCI image, as today | Register a task definition and update the service | CloudFront → ALB → Fargate |

The field is `App.Runtime` (`static` | `serverless` | `container`) and the
key is `deploy.runtime` in `airstrip.json`. Existing apps become
`container`. `App.Kind` (`web` / `job`) is unchanged and orthogonal; a job
is always `container`. The Redis add-on exists only on `container`, because
it is a sidecar in the task.

Tiers keep their meaning on every model. `standard` on `serverless` means
cold starts happen; `reliable` means provisioned concurrency of one, so
they do not.

### The front door moves to CloudFront

Today `*.{baseDomain}` is a wildcard CNAME to the ALB, and the ALB routes by
host. Static and serverless apps have no target the ALB can forward to (an
ALB → Lambda target caps responses at 1 MB and cannot stream), and the
platform manages no DNS, so per-app records are not an option. Therefore
**one CloudFront distribution becomes the front door for every app**, the
wildcard CNAME moves to it, and the ALB becomes an origin reachable only
from CloudFront (its security group admits the CloudFront managed prefix
list and nothing else).

Per-hostname routing to a different origin per app is the one piece of
CloudFront that needs choosing, and phase 1 starts with that spike:

- **Multi-tenant distributions** (CloudFront's per-tenant distributions
  with a shared template): one tenant per app, its hostname, its origin
  override (an S3 path, a function URL, or the ALB), created in seconds,
  with custom domains and their certificates handled per tenant. This is
  the shape the feature exists for. Verify quotas and per-tenant pricing
  against a platform with a few hundred apps before committing.
- **Fallback:** one distribution, a CloudFront Function on viewer request
  that looks the hostname up in a CloudFront KeyValueStore and stamps the
  origin choice and rewritten path on the request, and a Lambda@Edge
  origin-request function that switches the origin. Proven, but it puts an
  edge function on every request to every app.

Container apps notice nothing: the ALB still routes by host to each
service, so they keep their listener rule and the ~100-rule ceiling still
applies to them (only static and serverless apps stop consuming rules).
ALB access logs, `authenticate-oidc` sign-in gating and custom domains on
container apps keep working behind CloudFront with a cache-disabled
behavior that forwards every header, cookie and query string.

---

## 3. Choosing the model

Detection extends `api/internal/detect`, which already turns a repository
snapshot into a build plan. It gains `Runtime` on the `Plan` and a reason
in plain English, shown in the wizard ("Deploys as static files; no server
runs") and in Settings.

`ghapp.SnapshotFor` fetches the contents of `package.json`, `Procfile` and
`airstrip.json` only. It gains `next.config.{js,mjs,ts}`,
`svelte.config.js`, `nuxt.config.{js,ts}` and `astro.config.{mjs,ts}`, read
for one thing each (`output: "export"`, the adapter, the preset). No source
tree, no grep.

The decision is a table, not a heuristic, in this order:

| Rule | Result |
|---|---|
| `deploy.runtime` set in `airstrip.json` | That, always. Validated against the framework: `serverless` on a framework without an adapter is a warning and `container`. |
| `kind == "job"` | `container` |
| `Dockerfile` present | `container` |
| Next.js with a custom server (`start` script runs `node server.js` or similar, or `server.{js,ts}` at the root) | `container` |
| Any of `ws`, `socket.io`, `@nestjs/websockets`, `sockjs` in dependencies | `container` — the adapters do not carry websockets, and this is the one behavior a dependency list states plainly |
| Next.js with `output: "export"` | `static` |
| Next.js | `serverless` |
| Nuxt without `ssr: false` | `serverless`; with it, `static` |
| SvelteKit with `adapter-static` | `static`; any other adapter → `container` until an AWS adapter is adopted |
| Astro with `@astrojs/node` | `container`; otherwise `static` |
| Vite, CRA, Remix, plain `index.html` | `static` (Remix: `container`) |
| Anything else | `container` |

The rule is not "when in doubt, Lambda". The rule is "a framework we have an
adapter for, used the ordinary way, gets the adapter". A framework used an
unusual way gets a container and a sentence saying why.

Detection runs at creation and again on every deployment, the way
`airstrip.json` is re-applied. A change **to `container`** (someone added
`socket.io`) is applied on that deploy and named on the deployment and in
the audit log: leaving it would break the app. A change **away from
`container`** is offered in Settings and on the deployment, not applied:
the owner may be on `container` on purpose.

---

## 4. What each model needs

### `static`

- Build: in CodeBuild, `npm ci && npm run build` (or nothing, for plain
  HTML) with the existing per-app layer cache. No `pack`, no image. Trivy
  runs as `trivy fs` over the output with the same secret rules, so a key
  committed into `dist/` still blocks under the workspace's policy.
- Artifacts: `s3://{platform}-{stage}-sites/{slug}/{sha}/`. The last ten
  commits are kept; rollback is the pointer moved back.
- Pointer: the app's hostname → `{slug}/{sha}` in the KeyValueStore (or the
  tenant's origin path). Atomic; no invalidation, because every path under
  a new sha is a new object.
- Paused: the pointer says paused and CloudFront serves the platform's
  paused page.
- Cost: storage and requests. Nothing runs.

### `serverless`

- Build: in CodeBuild, the framework's build plus its adapter
  (`npx @opennextjs/aws build` for Next.js; `NITRO_PRESET=aws-lambda` for
  Nuxt). OpenNext's output is a set of directories: static assets, the
  server function, an image-optimization function, and for ISR a
  revalidation function, an SQS queue, a DynamoDB tag cache and an S3
  cache bucket. Each function is zipped; native dependencies match the
  build host, so functions are `x86_64` (the CodeBuild image is
  `STANDARD_7_0`, x86); `arm64` is a later optimization.
- Per-app stack: the CloudFormation stack stays the unit that owns shape
  (functions, alias, function URL with origin access control, security
  group, role, queue, table, cache bucket, log groups). A deploy does not
  update the stack: it uploads the zip and assets, calls
  `UpdateFunctionCode`, `PublishVersion`, `UpdateAlias`, and flips the
  pointer. The stack is updated only when the shape changes (a variable
  added, an add-on, a tier). Same principle as phase 0 for containers.
- Secrets: Lambda has no `secrets:` injection and a 4 KB environment
  limit. The zip carries a small platform wrapper as the handler: at cold
  start it reads `/{platform}/{stage}/apps/{slug}/*` from SSM through the
  function's role, sets them in the process, then imports the adapter's
  handler. The function's environment holds only the prefix and the
  platform variables (`PORT` is not among them; `AIRSTRIP_APP`,
  `AIRSTRIP_URL`, `NODE_ENV` are). Secrets stay in SSM and never land in
  the function configuration, which anyone with
  `lambda:GetFunctionConfiguration` can read.
- Database: the function runs in the VPC's private subnets with its own
  security group, so `DATABASE_URL` through the pooler works unchanged, and
  the pooler is the reason Lambda concurrency cannot exhaust Postgres. The
  RDS bundle ships in the zip; `NODE_EXTRA_CA_CERTS` points at it.
- Concurrency: reserved concurrency per tier (default 10 on `standard`, 50
  on `reliable`; settable in Settings up to a ceiling), which is the bound
  on both cost and the pooler's load. `reliable` adds provisioned
  concurrency of one.
- Streaming and size: CloudFront → function URL supports response
  streaming and is not subject to the ALB's 1 MB cap. That, not the
  adapter, is why the front door has to be CloudFront.
- Rollback: alias to the previous version, pointer to the previous assets.
  Both instant; the last ten versions are kept.

### `container`

Unchanged, plus phase 0: image-only deploys stop going through
CloudFormation, and the build gets its fixed overhead removed.

### Parity, per model

Every tab and every guardrail must say something true for every model.

| Surface | `static` | `serverless` | `container` |
|---|---|---|---|
| Logs tab | CloudFront standard logs for the hostname | `/aws/lambda/{platform}-{slug}-*`, tailed like `/ecs/…` today | as today |
| Metrics tab | Requests, bytes, 4xx/5xx from CloudFront | Invocations, duration p50/p99, errors, throttles, concurrent executions; requests from CloudFront | as today |
| Egress tab | "This app runs no server, so it makes no outbound connections" | The function's own security group means its VPC network interfaces belong to it alone; the control plane records their addresses the way it records task addresses, and the DNS + flow log join works unchanged | as today |
| Scan | `trivy fs` on the output | `trivy fs` on the build output and the zip | image scan, as today |
| Variables, Database tab, `dbguard`, pooler | n/a for variables (no server); Database add-on refused | identical | identical |
| Sign-in gating (flag off today) | not available; a gated request for it says so | not available | as today |
| Custom domains | per tenant (multi-tenant distributions) or deferred (fallback) | same | as today |
| Billing | not metered in v1; the workspace minimum applies | not metered in v1; reserved concurrency bounds exposure; `reliable` priced for its provisioned concurrency | task-hours, as today |
| Paused | pointer → paused page | reserved concurrency 0 and pointer → paused page | replicas 0, as today |

---

## 5. Consequences

### Good

- The Vercel audience gets the Vercel experience: a static site deploys in
  the time its `npm run build` takes plus a few seconds; a Next.js app the
  same plus a zip upload. Rollback is instant on both. No health checks,
  no rollout, no stack update.
- Previews for static and serverless apps cost nothing while idle, and
  there is no listener rule to consume, so the ~100-rule ceiling stops
  being the wall. The router-and-sleep design in `PRODUCT-GAPS.md` is
  needed only for container previews and can come later.
- A free tier is a pricing decision, not an engineering one: static and
  serverless apps already cost the platform cents.
- Container apps get faster too (phase 0), and their front door gains a
  CDN and a smaller attack surface (the ALB is no longer public). Their
  listener rules and the rule ceiling are unchanged; only previews of
  container apps still need the router for that.
- No behavior detection anywhere. Every decision is a fact about the
  repository that the wizard can show and the owner can override.

### Bad, and accepted

- **Three build paths and three deploy paths.** This is the cost, and the
  reason each model shares nothing: a shared abstraction over "files",
  "zip" and "image" would be the worst of all three.
- **The adapters are ours to keep working.** OpenNext is pinned per
  platform release and upgraded on purpose, with the Next.js sample as the
  gate. A Next.js major that OpenNext does not yet support means new apps
  on that major deploy as `container` with a note, not as a broken
  serverless app.
- **CloudFront in front of everything** is a one-time DNS change for the
  operator, a new core stack, and a per-request edge cost (small; CloudFront
  data transfer is cheaper than the ALB's). Container apps that depended on
  the ALB being the first hop (client IPs, for one) read
  `CloudFront-Viewer-Address` instead; the platform sets
  `X-Forwarded-For` correctly either way.
- **Cold starts** on `standard` serverless apps: one to two seconds for a
  Next.js server function after idle. `reliable` removes them at the cost
  of provisioned concurrency.
- **`static` and `serverless` apps cannot be sign-in gated** while gating
  is an ALB feature. The flag is off; if it is turned on, those apps say
  "sign-in is not available for this kind of app" rather than silently
  staying public.

### Neutral

- The per-app CloudFormation stack survives as the owner of an app's
  shape on every model. Deploys stop being stack updates on every model.
- `detect` keeps producing the build plan; the model is one more field on
  it.

---

## 6. Alternatives considered

1. **The first draft: the buildpack image on Lambda behind the Lambda Web
   Adapter, chosen by scanning source for websockets, SSE and large
   responses.** Rejected. `UpdateFunctionCode` on a container image takes
   30 seconds to two minutes while Lambda optimizes it, so deploys would
   not be seconds; the build, which is most of the five minutes, was
   untouched; an ALB → Lambda target caps responses at 1 MB and cannot
   stream, which disqualifies exactly the frameworks (Next.js serving its
   own chunks) the audience uses; and the detector's false positives land
   on the side that breaks customers' apps. Section 9 has the detail.
2. **Keep everything on Fargate and build wake-on-request.** Still the
   plan for container previews (phase 6). On its own it does nothing for
   deploy latency and keeps 20–45 s cold starts on previews.
3. **Move everything to Lambda.** No websockets, no workers, and worse
   economics for the always-on apps that are the paying core.
4. **Own hardware or microVMs**, as Railway and Fly did. The security
   posture and per-app IAM story depend on AWS primitives; not at this
   volume.

---

## 7. Implementation plan

Ordered so each phase is worth shipping alone. **Nothing here is started.**

### Phase 0 — Container deploys stop paying for what they do not need (S)

Independent of everything else and felt by every current customer.

- A platform build image for CodeBuild with `pack`, `trivy` and the Trivy
  database baked in, refreshed by `.github/workflows/mirror.yml`; the
  install phase and the database download go away (30–40 s per build).
- Target group health check every 10 s (20 s to healthy instead of 60);
  `HealthCheckGracePeriodSeconds` 30.
- For an image-only change, `RegisterTaskDefinition` + `UpdateService`
  directly (`awsx` gains both), polling the service's deployment instead
  of the stack. The app's desired state lives in Postgres; CloudFormation
  is re-rendered from it on the next shape change, so the stack can never
  disagree with the UI for long. This is the fix for the class of the
  2026-09-04 pause bug, not a repeat of it.
- Consider a CodeBuild reserved-capacity fleet once the provisioning wait
  is the largest remaining fixed cost; measure first.

**Done when:** a warm Node app deploys in about two minutes from push to
live, and a redeploy after a variable change in under one.

### Phase 1 — The edge, and static apps as files (M)

- Spike first: multi-tenant distributions versus the KeyValueStore +
  Lambda@Edge fallback (section 2). One week, with a written result.
- `infra/internal/stacks/edge.go` (or a new `cdn.go`): the distribution,
  the sites bucket (private, origin access control), the KeyValueStore or
  tenant template, the ALB as an origin, the ALB security group restricted
  to CloudFront. The wildcard CNAME moves to the distribution.
- `App.Runtime`, a migration defaulting existing rows to `container`, the
  API field, `deploy.runtime` in `airstrip.json` and its schema.
- `builder/buildspec.yml` gains a `static` path that builds, scans the
  output with `trivy fs`, and uploads to `{slug}/{sha}/`. The Paketo nginx
  path is retired.
- `api/internal/deploy/static.go`: on a successful build, flip the pointer;
  rollback is the same call with an older sha. When an app becomes
  `static`, its ECS stack is deleted.
- Logs and Metrics tabs for `static` (CloudFront logs and metrics).

**Done when:** every static sample deploys in under 30 seconds after its
build, runs no task, rolls back instantly, and container apps behind
CloudFront behave exactly as before.

### Phase 2 — Detection and the wizard line (S)

- `detect.Plan.Runtime` and the table in section 3, with a test per row on
  fixture trees; `SnapshotFor` reads the four config files.
- The wizard shows the model and its reason; Settings shows and overrides
  it; the deploy worker re-detects per deployment and applies or offers
  per section 3.

**Done when:** the wizard tells the truth about every sample and the
kitchen-sink sample is `container` for the right reason (Redis).

### Phase 3 — Serverless for Next.js (L, the core)

- Buildspec path: `next build` via OpenNext, zip the functions with the
  platform wrapper and the RDS bundle, `trivy fs`, upload.
- `api/internal/awsx/lambda.go`: `UpdateFunctionCode`, `PublishVersion`,
  `UpdateAlias`, function configuration, versions cleanup.
- `stacktemplate`: a second spec shape rendering the OpenNext resources
  (functions, alias, function URL with OAC, security group, role scoped to
  the app's SSM prefix and its own bucket/queue/table, log groups).
- The worker branches on `app.Runtime` after the build.
- Logs, Metrics and Egress tabs for `serverless` (section 4 table);
  concurrency in Settings; `reliable` as provisioned concurrency.
- Guard rails in words: a throttled function, a cold-start-heavy app, an
  ISR revalidation failure each explain themselves on the deployment or
  the Overview, naming what to change.

**Done when:** the Next.js sample (App Router, SSR streaming, ISR, image
optimization, `DATABASE_URL` through the pooler) deploys in the time of
its build plus seconds, serves through CloudFront, appears in every tab,
rolls back instantly, and costs nothing idle.

### Phase 4 — Nuxt, then others (M each)

Nitro's `aws-lambda` preset for Nuxt reuses everything from phase 3 with a
different handler layout. SvelteKit and Astro SSR join when an AWS adapter
is adopted deliberately, one per framework, each with its own sample.

### Phase 5 — Previews for static and serverless apps (L, the payoff)

- `pull_request` events (`opened`, `synchronize`, `reopened`, `closed`) in
  `api/internal/ghapp/webhook.go`.
- A preview app per PR, `{slug}-pr-{n}`, on the parent's model; hostname
  `{slug}-pr-{n}.{baseDomain}`; a PR comment with the URL, updated per
  deploy; deleted on close and after N idle days.
- Preview databases: a database per preview on the shared instance, empty,
  dropped with it, and a per-workspace preview cap by tier because each is
  a role, a pooler pool and a database for the guard to watch.
- Container apps get no previews in this phase; the PR comment says so and
  names phase 6.

**Done when:** opening a PR on the Next.js sample produces a URL in the
time of its build, and closing it removes everything.

### Phase 6 — Previews for container apps (L, the fallback plan)

The router-and-sleep design from `PRODUCT-GAPS.md`, unchanged, now needed
only for container previews: for cost, and because container previews
still consume listener rules, which the router replaces with one wildcard
rule.

### Phase 7 — Metering serverless (M)

When serverless traffic is large enough to matter: invocations and
GB-seconds per app into `usage_hours`' successor, priced per tier.

---

## 8. How to verify

- Samples, one per row of the table in section 3 that we claim to support,
  each deployed by the phase that adds it. The kitchen-sink sample
  (Postgres, Redis, storage, jobs, sign-in) stays `container` and keeps
  working.
- The parity table in section 4, walked per model: variables, `DATABASE_URL`
  through the pooler, logs, metrics, egress, rollback, paused, custom
  domains, per-app IAM.
- Timing, recorded here: push-to-live for the Vite sample, the Next.js
  sample and a warm Node container, before phase 0 and after each phase.
  Every deployment now carries the numbers: the deployment row's note ends
  with `build N s · scan and upload N s · setup N s · waited N s for a
  machine` (CodeBuild's own phases), and the control plane logs
  `deployment live` with `secondsSinceQueued`, the push-to-live figure.
  What "near instant" means, against the platforms the audience knows:
  Vercel and Netlify restore `node_modules` and the framework's cache
  before the install, upload only what changed, and flip a pointer, so
  push-to-live is the framework's own build plus roughly ten to twenty
  seconds. The equivalent budget here, after the framework's build, is:
  the secret scan of the output (seconds), the upload (seconds), one
  worker tick (up to three seconds) and the key-value write (seconds), so
  under thirty seconds is the bar; a warm dependency cache makes the
  install seconds too. The one fixed cost with no equivalent at Vercel is
  CodeBuild's wait for a machine (`waited N s for a machine`, twenty to
  sixty seconds on the standard fleet); if the recorded numbers show it
  dominating, a reserved-capacity fleet removes it at a fixed monthly
  cost. That is a measurement to make on the first real deploys, not a
  guess to build on.
- Cost, recorded here: a serverless and a container app at 0%, 10% and 50%
  duty, and the same for twenty concurrent slow requests, since Lambda
  bills per concurrent execution and Fargate per task.
- Go tests as usual: `go test -race -count=1 -p 1 ./...` with a docker
  Postgres (see `docs/ARCHITECTURE.md`), `cd infra && go build ./... && go
  vet ./...`, and the web checks in `web/README.md`.

---

## 9. What changed from the first draft, and why

The first draft (2026-09-04) reached the right conclusion — the runtime
should be chosen per app and idle apps should cost nothing — by the wrong
mechanism. Kept for the record:

| First draft | Why it was dropped |
|---|---|
| Put the buildpack **image** on Lambda behind the Lambda Web Adapter | A container-image function's `UpdateFunctionCode` takes 30 s to two minutes; "publish a version, move the alias, seconds" is true only for zips. The build, most of the five minutes, was untouched, and a second image build was added. |
| Route Lambda through the **ALB** as a target | 1 MB response cap, no streaming. Next.js serving its own `/_next/static` chunks would break on an ordinary app. The audience this is for is the audience it disqualifies. |
| **Detect behavior** from source (websockets, SSE, large responses, in-process cron) | `SnapshotFor` reads one directory and two files; the tree was not available. More fundamentally, a false "eligible" breaks a customer's app in production and a false "ineligible" costs $2.82. Vercel does not detect; the adapter is the contract. |
| Static apps: "sync to a per-app prefix and invalidate" | Not atomic, not instantly reversible, and an invalidation is 30–60 s against a 30-second goal. Per-commit prefix plus a pointer is both. |
| `lambda` as the default for previews, with `container` previews "deferred to the fallback plan" | That built Lambda *and* the router *and* a detector. Now the router is needed only for container previews, and no detector exists. |
| Silent on DNS | With no per-app DNS, static and serverless apps had no way to be reached. CloudFront as the single front door is the missing piece; it also takes the ALB off the public internet and keeps static and serverless apps out of the listener-rule count. |

---

## 10. Open questions

1. **Multi-tenant distributions or the edge-function router?** The phase 1
   spike decides; the answer settles custom domains for static and
   serverless apps too.
2. **`trivy fs` versus the image scan.** For infosec review: the output
   scan covers the app's files and its `node_modules`; it does not cover
   an OS layer, because there is none. Confirm that is acceptable and
   document the difference on the deployment.
3. **Where `reliable` lands for serverless.** Provisioned concurrency of
   one is ~$11/month at 1 GB; is that the tier's price, or is `reliable`
   simply "no cold starts" at cost?
4. **Previews and sign-in.** Still open from the first draft; now with the
   added fact that static and serverless previews cannot be gated by the
   ALB at all.
5. **Adapter policy.** Who upgrades OpenNext, how often, and what the
   sample has to pass. Write it down before phase 3 ships.

---

## 11. Customer-facing UI, decided

Picked by Alex on 2026-09-05 in the Runway Runtime Wizard
(https://claude.ai/code/artifact/ea2c0727-a98f-487c-a78f-8f7743be6287).
Wording leans on what Vercel, Netlify and AWS already say, so a
less-technical customer has less to learn. Each row lands with the phase
that makes it true; nothing is built ahead of its phase.

| Surface | Decision | Phase |
|---|---|---|
| The words | **Static site / Serverless / Container.** API values stay `static` / `serverless` / `container`. | 1 |
| New app → Configure | Three radio cards under the Website / Scheduled job picker, the detected one preselected and tagged "Detected", with a one-line hint naming the framework and when to change it. | 2 |
| App header and board card | A chip beside the name on every app, all three models (like the "Scheduled job" chip). | 1 |
| Deployment stepper | Five steps everywhere; the fourth reads **Publish** on static and serverless, **Rollout** on containers. The detail line carries the real numbers ("214 files · 3.1 MB"). | 1 |
| Overview tiles and Metrics | Requests, Errors and Response time on every app, plus a fourth tinted tile the model owns: CPU (container), Running now (serverless), Bandwidth (static). The Metrics tab charts the same four. | 1, 3 |
| Settings | A **How it runs** select at the top of Build and run; the hint names the detected model and when Container is the right answer. | 2 |
| A deploy moves the app to Container | A dismissable banner under the header ("This app now runs as a container. Deployment #43 added socket.io… Same address; billed by the hour from now on") plus the line on the deployment row and in Recent activity. | 2 |
| An app could run cheaper | One line on the Overview's Attached card: "Runs as Container · could run serverless", linking to Settings. Never applied automatically. | 2 |
| Tabs that do not apply | Kept, dimmed, opening on one sentence that says why ("This app is static files on a CDN. It runs no server, so it makes no outbound connections and has no server logs."). | 1 |
| Add-ons a model cannot have | Shown disabled with the reason and the way to get it ("Redis runs inside a server. Switch this app to Container under How it runs to add it."). | 1 |
| Tier | Same two cards; the descriptions change per model (serverless Standard: cold starts; Reliable: one copy kept warm). Hidden on static apps. | 3 |

Every piece is a component under `web/src/ui` with a Storybook story, per
the redesign rules. Previews get their own wizard before phase 5.

---

## 12. As built (2026-09-05)

Everything in section 7 except phases 5–7 (previews, container previews,
metering) is implemented and green; nothing is committed or deployed yet.
Where the build departed from the plan above, this is why.

| Decided in the plan | As built | Why |
|---|---|---|
| Phase 1 spike: multi-tenant distributions or an edge-function router | **Multi-tenant distributions**, no spike needed: `CfnDistribution` with `ConnectionMode: tenant-only`, `CfnConnectionGroup`, `CfnDistributionTenant` are in the pinned CDK (2.237.1). One connection group, three distributions (`cdn` stack), one tenant per app hostname created by the control plane, the control plane and Dex as tenants from CDK. | Solves per-host routing and custom-domain certificates in one mechanism. |
| Custom domains "deferred to the spike" | **Each custom domain is a tenant of its own** with a managed certificate CloudFront issues over HTTP once the domain points at `{slug}.{baseDomain}`. One CNAME for the customer; no validation record. `domains` no longer touches ACM or the listener. | The old ACM-on-listener flow cannot work behind CloudFront. |
| Container apps forward the viewer's Host to the ALB | The container distribution's origin is **`alb.{baseDomain}`**, a record the operator points at the load balancer, covered by the wildcard certificate. | The edge verifies the origin's certificate against the origin domain or the forwarded Host; a custom domain's Host is not on the wildcard. |
| Serverless functions get `PORT`, LWA-style | Serverless functions are **zips behind function URLs (`AuthType: NONE`, response streaming)**. The edge sends `x-origin-verify` from a generated Secrets Manager secret; `platform.mjs` refuses requests without it. `platform-init.mjs` (via `NODE_OPTIONS=--import`) reads the app's SSM prefix and the secret at cold start, so no variable is ever in the function's configuration. | OAC on function URLs cannot sign request bodies (a form post would 403); the function's configuration is readable to anyone with `GetFunctionConfiguration`. |
| `reliable` on serverless = provisioned concurrency of one | **A warmer function** (the platform's own, `builder/serverless/platform-warmer.mjs`, on a 5-minute schedule) keeps one copy warm by pinging the server function, which the wrapper answers without waking the adapter. Every serverless build packages it, whatever the adapter, so a tier change reuses the build and Nuxt gets it too; only a reliable-tier stack creates the function. Priced by `PRICE_RELIABLE_SERVERLESS_USD` (default $11) through the meter as CPU size 0. | Provisioned concurrency needs a published version and an alias, which the stack cannot own without drifting on every deploy. OpenNext's warmer only exists for OpenNext. Revisit if the warmer proves insufficient. |
| Routing serverless assets vs server by a function | CloudFront Functions cannot change the origin, so the serverless distribution has **behaviors by path** (`/_next/static/*`, `/_nuxt/*`, `/_next/image*`, and the public folder's usual extensions) to S3 or the image function; a function rewrites asset paths to the deployment's prefix and stamps `x-forwarded-host` for the server (the origin request policy is AllViewerExceptHostHeader, because a function URL needs its own Host). | A public file with an unusual extension is served by the app, not the CDN; documented, not fixed. |
| Static deploy: "pointer flip" | The pointer is an entry in a **CloudFront KeyValueStore** keyed by hostname (`{r, a, m, ad, paused}`); the static distribution's function resolves paths from it (`spa`: extensionless → `index.html`; `pages`: `/about` → `/about/index.html`, with the build copying `about.html` there). Paused apps get a paused page from the function; missing objects get the platform's `_platform/404.html`. | A key-value write propagates in seconds and needs no invalidation. |
| Phase 0 direct ECS | `ShapeHash` (the rendered template with the image or artifact blanked) is stored on the app; a matching render registers a task definition revision and `UpdateService` directly, and the service's own deployment is what the worker follows. Serverless deploys do the same with `UpdateFunctionCode`. | The app record is the truth; CloudFormation is re-rendered from it whenever the shape changes. |
| OpenNext pinned | `OPENNEXT_VERSION` in the buildspec is `^3.5` until the Next.js sample has verified an exact version; the repo's own `open-next.config.ts` wins over the platform's. | Cannot verify an exact version without a real build. |
| Two CloudFront distributions per… | The `cdn` stack is optional (`CDN_ENABLED`, default true). Without it every app is a container behind the ALB as before, and static and serverless are refused with a plain reason. | Nothing existing breaks if the edge is not deployed. |
| A runtime change moves the address at once | **The tenant moves when the new runtime's rollout is live**, not when the setting changes: `SyncTenant` runs at the end of every rollout (before the edge entry is read on static and serverless, after the service is healthy on containers) and rewrites a tenant only when its distribution, hostnames or origin parameters differ from what CloudFront has. A site that stops being a container or serverless app has its stack deleted after publishing (`stack.retired` in the audit log); an app that becomes a container gets its image repository at its first build. | Moving the tenant first left the address serving nothing (no edge entry, or no listener rule yet) for the length of a build. |
| The ALB "admits the CloudFront managed prefix list and nothing else" | **Not built.** The ALB's security group is unchanged; `alb.{baseDomain}` is a plain record and the ALB still answers the internet directly. | Restricting the group before the wildcard moves would take every app down, and the prefix list is a context lookup the synth cannot do offline. Do it as a follow-up after the cutover, from the console or with `ec2.PrefixList.fromLookup` once `cdk.context.json` carries it. |
| Serverless assets by extension | The `*.ico`, `*.png`, `*.txt`, `*.xml`, … behaviors send **every** such path to S3, including ones Next.js generates from `app/robots.ts`, `app/sitemap.ts`, `app/icon.tsx`, `opengraph-image.tsx` or an `app/favicon.ico`, which live in the server function and answer 404 from S3. A file in `public/` works. | CloudFront Functions cannot pick an origin, and a tenant-wide list of `public/` names does not fit the key-value store. The fix worth doing is an origin group on the asset behaviors (S3 first, the server function on 403/404) with the wrapper stripping the assets prefix; it needs a real deploy to verify and is not built. Nothing warns the owner yet. |
| Custom domains on delete | `deploy.finishDelete` calls `domains.RemoveTenants` through a hook, so an app's domain tenants (and their managed certificates) go with the app and the domain can be added elsewhere. | A tenant left behind would refuse the domain to any other app. |
| "Deploys in the time of its build plus seconds" | Static and serverless builds **cache `node_modules`** in the build cache bucket as one archive keyed by the lockfile's hash (restored before the install, saved once per lockfile change; `.next/cache` saved every build), run the **source vulnerability and secret scan in the background** during the install and build and scan only the output afterwards (the reports are merged for the gate), skip the registry login, and swap a serverless app's functions **in parallel**. The worker ticks every three seconds instead of ten. CodeBuild's phase durations are recorded on every deployment (section 8). | Without these, an unchanged static site paid a full `npm ci` and a full source scan after every push, and a serverless deploy waited for four code swaps one after another. The numbers to verify the goal against did not exist. |
| Trivy on the serverless zip | `trivy fs` scans the repository (source, lockfiles) with `.open-next` and `.output` skipped; the zips themselves are not scanned. | The zips contain what the lockfile already describes, bundled; scanning them twice reports the same findings under different paths. |
| Nuxt behind the edge | Nitro's `aws-lambda` preset reads the function URL's own `Host`; `useRequestURL()` and absolute redirects see it unless the app opts into `x-forwarded-host`. OpenNext reads `x-forwarded-host` itself. | Documented for Nuxt apps; not fixed in the platform. |

**Cutover for an existing platform** (`infra/README.md`): deploy the `cdn`
stack; add `alb.{baseDomain}` → the ALB; move `*.{baseDomain}` from the
ALB to the connection group's routing endpoint; the control plane creates
tenants for existing apps at boot (`ReconcileTenants`) and their custom
domains re-issue through tenants (`domains.Reconcile`). Custom domains are
briefly unserved between the DNS move and their certificate issuing.

**Not verified without a real deploy:** tenant parameters in an origin
domain name (`{{serverHost}}`); the speed of tenant creation; OpenNext's
output layout against `OPENNEXT_VERSION` (the tag seed's shape and the
function directories were checked against the OpenNext source on
2026-09-05); CloudFront standard logs v2 field names in Logs Insights
(`x-host-header`, `time-taken`, `x-edge-result-type`); that a cache policy
keyed on `x-forwarded-host` (serverless) and on nothing (static, the path
already carries the tenant's prefix) behaves as intended, since a cache
policy's headers are also forwarded and a function URL refuses a foreign
`Host`; the stack role's Lambda permission list against the
`AWS::Lambda::Function` handler; `UpdateDistributionTenant` moving a tenant
between distributions and re-sending `ManagedCertificateRequest` on an
issued certificate. Each is one place to fix.
