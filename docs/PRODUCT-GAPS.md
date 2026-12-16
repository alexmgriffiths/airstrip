# Product gaps

Current priorities and implementation status: [LAUNCH-GAPS.md](LAUNCH-GAPS.md).
Deferred cloud checks: [AWS-VALIDATION-GAPS.md](AWS-VALIDATION-GAPS.md).
The review below is historical; its deployment and billing descriptions predate
the remediation and the two-runtime rollout work.

Reviewed 2026-09-04, from the position of someone who uses Railway and has
tried Heroku, Netlify and Vercel, and who is deciding whether to move a real
project to Airstrip. This is a log to decide from, not a plan: nothing here
is scheduled. Add a decision to a row when one is made.

The comparison is deliberately against what those products ship today, not
against what an internal deploy tool needs. Airstrip was the latter until
recently and most of these gaps are that history showing.

## What already beats the market

Worth writing down so it does not get rebuilt or traded away.

- **Failures explain themselves.** "The health check at /healthz answered 404,
  so the app does not serve that path" and scan findings that name the
  package, the fixed version and the command to run. The incumbents hand over
  a build log. This is the most differentiated thing in the product and it is
  currently unmarketed.
- **Deploy correctness.** A push during a build supersedes it, a push during a
  rollout queues, cancel works, a stalled stack is detected and retried once,
  an already-built commit reuses its image. Several competitors have raced
  users into a broken state; this one does not.
- **Isolation and evidence.** A role and security group per app, secrets only
  in SSM, per-app database roles with enforced limits, a pooler, a guard, and
  egress evidence. If a customer ever asks a compliance question the answer
  exists already.
- **Config as code.** `airstrip.json` is read at creation and re-applied on
  every deploy, and Settings shows which keys the file owns.

Recommendation: stop investing here until a customer asks. It is ahead.

## Gaps, in the order a new customer hits them

Size is rough: S is days, M is a week or two, L is longer, XL is a project.

| # | Gap | Noticed | Why it matters | Size | Decision |
|---|---|---|---|---|---|
| 1 | **No preview deploys per pull request** | First PR | Table stakes at Vercel, Netlify and Railway. For a frontend team this alone is disqualifying. Needs per-PR stacks, hostnames, certificates and cleanup | XL | undecided |
| 2 | **No CLI** | First hour | `railway logs`, `heroku run bash`, `vercel dev`. No local link, no one-off shell, no tail. Power users live here | L | undecided |
| 3 | **Deploys take minutes** | First deploy | Buildpack, then scan, then a CloudFormation stack update. Vercel is under a minute. This is the daily comparison and no feature list compensates | XL | undecided |
| 4 | **No volumes** | First stateful app | SQLite, uploads to disk, any data directory has nowhere to live. Railway and Fly both have them. EFS is the AWS answer and it is not cheap or fast | L | undecided |
| 5 | **Redis has no persistence** | First cache use | It is a sidecar in the app's task, so it empties on every deploy. A session store that empties reads as broken, not as documented | M | undecided |
| 6 | **No private networking between apps** | First two-service app | A frontend cannot reach its API except over the public internet. Railway's private networking is a headline feature. Cloud Map plus a security group rule is the shape | M | undecided |
| 7 | **One app per repo, no project grouping** | First monorepo | A Railway project holds web, worker and database as one thing with shared variables. Airstrip has loose apps in a workspace | L | undecided |
| 8 | **No long-running worker process type** | First queue | There are web apps and scheduled jobs. A queue consumer has no home: a job that never exits is not a job | M | undecided |
| 9 | **Postgres is 2 GB and 10 connections on shared hardware** | First real dataset | Better engineered than Railway's and smaller, and smaller is what the customer sees. No customer-visible backups or restore either | L | undecided |
| 10 | **No log search, no drains, 14 days** | First incident | Following live is not finding yesterday's error | M | undecided |
| 11 | **No free tier** | Signup | Card before the first deploy. Railway does this too, but Vercel and Netlify do not, and Airstrip has no brand to justify the friction | S | undecided |
| 12 | **No autoscaling** | First traffic spike | Replicas are fixed and capped by tier | M | undecided |
| 13 | **GitHub only** | Signup | No GitLab, no Bitbucket, no email sign-in | M | undecided |
| 14 | **Single region** | Evaluation | us-east-1 only. Railway and Fly let you choose | XL | undecided |
| 15 | **No templates or one-click deploys** | Discovery | Railway's template marketplace is a real acquisition channel | M | undecided |
| 16 | **No status page or incident comms** | First outage | Nothing tells customers what is happening | S | undecided |

## The structural risk

One CloudFormation stack per app is why deletes are clean and drift is
visible, and it is also why deploys take minutes and why an app can get
wedged in a stack state. The pause bug found on 2026-09-04 (an app showing
Paused while still serving, because the stack was never re-rendered) was an
instance of this class: the truth lives in a stack that has to be updated,
and anything that skips the update leaves the UI lying.

Railway moved off a hyperscaler partly to control this. If deploys stay in
the minutes, "it is slow" is the review Airstrip gets, and gaps 1, 3 and 7
all get harder while the per-app stack remains the unit.

Worth a decision on its own: keep CloudFormation and accept the latency, or
move the app unit to something the control plane drives directly (the ECS
API plus a listener rule) and keep CloudFormation only for the core stacks.

A larger option covering the same ground, plus previews and a free tier, is
written up as an ADR: **`docs/adr/0001-runtime-selection.md`** — a
deployment model per framework (static files, framework adapter on Lambda,
or a container), chosen from `package.json`, behind one CloudFront front
door. Read that before acting on gaps 1, 3 or 11.

## If only three get done

1. Preview deploys per pull request.
2. A CLI.
3. Volumes.

Those three move Airstrip from "a well-built internal platform someone opened
up" to something a Railway user could switch to.

## Costed option: previews, and the router that makes them affordable

Added 2026-09-04 against gaps 1 (previews), 3 (deploy latency) and the ALB
rule ceiling. Alex wants all of the cost measures below.

**The problem.** A preview per branch on today's architecture is a Fargate
task at about $2.82/month on Spot even when idle, plus one ALB listener rule.
Twenty branches on one app is ~$56/month, and the listener rule quota (100 by
default) is the harder wall: a few apps with previews exhaust it.

**Cost measures, cheapest first**

1. **Static previews run nothing.** A static app's preview is an S3 prefix and
   a CloudFront behavior: fractions of a cent, no task, no rule. Covers most
   of the Vercel/Netlify audience and reuses the existing static builder.
2. **Sleep by default.** Idle 30 minutes, scale to zero, wake on request. At
   ~2 hours of real use a day that is ~8% of the cost: twenty previews go from
   ~$56 to ~$5/month.
3. **Expire.** Delete on PR close, and after N days without traffic.
4. **Preview databases are already cheap here.** One shared Postgres with a
   database and role per app means a preview database costs storage, not an
   instance. This is an advantage over Railway, where it is another container.
5. **Bound the builds.** Build on PR open and update, not every branch push;
   keep the layer cache warm. Twenty active branches otherwise runs ~$30/month
   of CodeBuild on a busy app, and build time does not sleep.

**The router.** Wake-on-request is impossible with an ALB alone. One
always-on service (~$9/month for the whole platform) takes a single wildcard
listener rule, routes by Host header, and when a preview has zero tasks starts
it and answers with a progress page until it is healthy. It pays for itself
three times: it enables sleep, it removes the listener-rule ceiling that
otherwise caps the platform near a hundred apps, and it is the same component
a future free tier would need to sleep production apps.

**Cold start, and why it is acceptable**

Naive wake is 20-45 seconds. Four measures bring it to 15-25 and make it rare:

- **Answer, do not hold.** The router returns a "starting this preview" page
  that polls and reloads. A visible wait reads differently from a hang and
  avoids browser and load balancer timeouts.
- **Bypass target registration.** The router forwards to the task's private IP
  directly, so there is no target group registration or healthy threshold:
  30-60 seconds removed. Only possible because the router exists.
- **Attack the image.** What remains is ENI attach (5-10s), image pull
  (dominant), then app boot. Smaller images and Fargate's Seekable OCI lazy
  loading cut this materially.
- **Make the common case warm.** Start the task as soon as a preview build
  finishes, so whoever just pushed finds it warm; and keep the most recently
  updated preview per app awake while sleeping the rest (one task per app, not
  twenty). What still pays a cold start is a two-week-old branch, where 20
  seconds behind a progress page is fine.

Vercel's previews cold start too; theirs is ~1 second because it is a
serverless function, not a container. That gap is the price of running real
containers, and nobody switches away over a stale preview taking twenty
seconds. They switch over previews not existing.

**Pricing.** Include N previews per workspace by tier, sleep on, hard expiry,
so one enthusiastic monorepo cannot cost real money.

## Already decided, not gaps

- **Four custom domains per app.** An ALB rule holds five host values and the
  platform address takes one. Raising it means more than one rule per app.
  Decided 2026-09-04: leave it.
- **Five-minute minimum job interval.** A cost and scheduler floor; Railway's
  is the same. Decided 2026-09-04: leave it.
- **Sign-in in front of customers' apps.** Built, then turned off behind the
  `app-sign-in-gating` flag pending a product decision. The code and the Dex
  stack are intact; the flag and `DEX_ENABLED` turn it back on.

## September 6 safety review additions

The earlier claims about deployment correctness and isolation above are
superseded by the confirmed defects and fixes in [REMEDIATION.md](REMEDIATION.md).
Those fixes must be rolled out and exercised in AWS before customer builds.

| Gap | Required outcome |
|---|---|
| Billing collection lifecycle | Invoice creation/finalization, payment failures, retries, credits, cancellation and reconciliation with Stripe. |
| Complete usage accounting | Build minutes, bandwidth, Lambda requests/duration, storage, jobs, partial hours and recovery across meter downtime. Hourly receipts now deduplicate restarts but remain sampled usage. |
| Effective spending limits | Bound ongoing resource use as well as admission of new deployments; define suspension, notifications and recovery. |
| Customer database recovery | Documented backups, restore/PITR workflow, recovery objectives and regular restore tests. |
| Shared database resource isolation | Enforce CPU, memory and disk boundaries. Connection limits and role session defaults do not provide these boundaries. |
| Environments and multi-service projects | Separate preview/staging/production configuration, monorepo services and private connectivity. |
| Scale and orphan reconciliation | Manage KVS file-manifest capacity, retained immutable assets, Lambda code storage, expired per-build IAM roles and abandoned AWS operations. |
| Fully versioned serverless background work | Coordinate background revalidation, warming, ISR state and runtime secret revisions with HTTP release publication. |
