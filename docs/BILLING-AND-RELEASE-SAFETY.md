# Billing and release safety implementation

Updated locally on 2026-09-07. Cloud behavior still requires the deferred
checks in [AWS-VALIDATION-GAPS.md](AWS-VALIDATION-GAPS.md).

## Releases and retention

Runtime variables and the app's origin key are copied into an immutable SSM
subtree for each release. Retries reuse completed snapshots and clear incomplete
copies. Container task definitions and published Lambda versions reference that
subtree; environment revisions saved during rollout remain reconcilable.

OpenNext releases have separate S3 cache prefixes, tag tables, FIFO queues and
qualified revalidation consumers. Cache/tag seeding completes before the server
health probe and publication. Revalidation uses its qualified server URL and own
origin key, ignoring the hostname supplied by the queue record. The warmer targets
a qualified release. Legacy unqualified consumers and warmers are disabled by the
updated app template. The per-release resource stack adds deployment work and
needs latency/cost validation.

A periodic janitor works from the full deployment history. It retains at least
ten recent attempts and thirty days of releases, then removes obsolete background
stacks, function aliases/versions, SSM snapshots and unreferenced artifacts. Build
roles older than three hours are reconciled separately; their access already
expires after two hours. Static apps retry retiring obsolete app stacks.

Routing publication reserves space before writing KVS: 512 KiB per app, 4 MiB of
the shared store, with headroom for hostname pointers. Retained immutable assets
have a 1 GiB allowance per app. Old membership/object pairs expire after thirty
days without adoption when no live or unfinished deployment references them.
Rollback restores retained immutable assets from its original artifact.

Runtime/tier changes now allocate a distinct compute generation. Stable storage,
public routes and production schedules stay in the root stack. Candidates pass
health before routing changes; publication intent and the previous root template
are persisted before mutation. Failures restore prior routing and the previous
ECS revision where needed. Previous compute drains for fifteen minutes before
cleanup. Storage removal waits for successful publication, old compute cleanup
and CloudFormation relinquishing ownership.

Quota claims precede creation and survive deleted app/deployment records. Admission
uses regional CloudFormation, SSM, Lambda code/reserved concurrency, Fargate
on-demand/Spot CPU and ALB rule/target-group observations, plus pending claims and
headroom for recent observations. Cloud inventory discovers untracked stacks;
explicit deletion tombstones permit cleanup, otherwise the resource is quarantined.
Quota headroom does not guarantee regional/AZ capacity or cover every AWS quota.
Snapshots are dated before the first provider read and stale observations are
refused. Fargate usage discovery currently covers ECS, not EKS Fargate pods;
subnet IP/ENI capacity, IAM limits and other services need additional admission
coverage before sharing an account with unrelated workloads. Quarantined discovery
records are persisted for operator review; absence of a database row alone never
authorizes deletion of a newly discovered cloud stack.

## Accounting and spending controls

Compute accounting uses durable resource cursors and decimal micro-dollar amounts.
Publication, suspension and app deletion close the preceding interval. Concurrent
meters share the cursor, intervals split at UTC month boundaries, restarts do not
add an hour, and changing prices preserves the price of already recorded usage.
Existing live workloads begin at adoption; historic hourly samples are imported
once at the upgrade price. Previously incorrect historical samples cannot be
reconstructed, so collection starts at an explicit configured date.

Additional observations use stable operation/interval identities. Increasing
provider totals add only the difference; a decrease raises a reconciliation error.
Exemption history prevents a later exemption change from charging free periods.

Spending/payment restrictions persist before cloud operations. The controller
retries stopping builds, services, Lambda concurrency, warmers and job schedules.
Desired app settings are preserved. Raising a cap requires explicit resume.
Confirmed invoice payment automatically restores an otherwise eligible workspace;
failed-payment webhook handling attempts suspension immediately. Cancellation
pauses workloads and retains stored data; accrued usage remains payable.

Stopping thresholds use recorded usage and separate included allowances. Provider
reporting, controller downtime and asynchronous shutdown can cause consumption
overshoot. The invoice applies historical spending authorization; Airstrip absorbs
unauthorized overrun. Retained data and shared infrastructure are not deleted when
a workspace is paused.

## Invoices

Closed UTC months are frozen after a reporting delay. Invoice records and line
items persist before Stripe calls. Retries locate the existing provider invoice,
even after the provider's idempotency window, and attach exactly one aggregate
charge line to that invoice. The draft is verified again before finalization.
Signed webhooks use timestamp-bounded HMAC verification, durable event IDs and
current provider state so an old failure notification cannot undo a paid invoice.

Late usage goes onto a subsequent invoice. It first consumes any minimum already
paid for its original month, avoiding a second charge for the same allowance.
Inactive months do not create a new monthly minimum. Outstanding usage/invoices
prevent workspace deletion; frozen invoices and ledger evidence survive deletion.

The billing page shows usage, included allowances, reporting checkpoints, the
overage preference, invoices, payment state and explicit suspension/resume controls.
The draft minimum is now $20 with the same amount of included compute credit.
See [PAID-BILLING-CONTRACT.md](PAID-BILLING-CONTRACT.md) for the exact scope and
remaining commercial blockers. Invoice collection is **off by default**.

Configuration for a future deployment:

- Existing `PRICE_*` values retain their meaning; compute prices use 730 hours.
- `BILLING_USAGE_RATES_JSON` maps supported metrics to USD per recorded unit.
  Additional metrics default to zero and have included safety allowances; nonzero
  provider-rate overrides are refused with collection enabled under this contract. `app_seconds` is
  internal minimum-eligibility bookkeeping and cannot have a nonzero price.
- `BILLING_COLLECTION_ENABLED=true` requires Stripe keys, `STRIPE_WEBHOOK_SECRET`
  and an explicit `BILLING_COLLECTION_START=YYYY-MM-DD`. The initial enabled
  collection boundary is persisted and cannot be changed without reconciliation.
- The signed endpoint is `POST /webhooks/stripe`. Owner actions are
  `POST /api/v1/workspace/billing/resume` and `/cancel`.
- Bootstrap the new webhook-secret parameter before a future control-plane roll.
  Apply migrations through `0030` with old hourly metering stopped; do not mix
  old and new accounting workers during adoption.

## Metering coverage still missing

The additional usage collectors are observational, not a complete provider bill:

- Build ownership now survives deployment/app deletion. Provider phase durations
  exclude queue time; billing-accurate rounding and cross-month allocation still
  need a separate priced provider-build contract.
- Lambda inventory spans published generations. Duration is weighted by the
  memory of each function kind. Provider billed duration, initialization/streaming
  charges and provisioned concurrency are not a complete reconciled AWS bill.
- App storage records StandardStorage byte-days. Shared artifact/cache storage,
  other storage classes and request charges need additional attribution.
- CDN transfer includes platform/custom hostnames using historical ownership and
  request date/time. Container outbound, NAT, cross-AZ and direct origin transfer
  remain uncovered. The Logs Insights query must be checked against actual delivery.
- Jobs have durable terminal evidence and ownership after app deletion. Full
  provider billing dimensions, image-pull time and splitting across month/price
  boundaries remain gaps, so no paid provider job rate is enabled.
- Collectors now isolate app failures and replay recent windows. Queries run every
  five minutes over completed hours, with daily replay cursors for late arrivals.
  Source completeness and recovery beyond log retention still require evidence;
  a missing reporting source does not advance the checkpoint.
- Refunds, disputes, automated downward corrections/credit notes, tax handling and
  customer notifications need their own completion work before broad paid launch.

Do not assign customer prices to incomplete usage categories until their coverage
and reconciliation are validated. These are tracked gaps, not assumed zero usage.

## Local validation completed

- Full API race suite, including migrations, HTTP, provisioning, usage, invoice,
  exemption and retention integration tests on disposable PostgreSQL 16.
- API and infrastructure `go vet`; infrastructure unit tests and local CDK
  synthesis with placeholder account/domain values.
- Nine Node wrapper/revalidation tests; frontend TypeScript/Vite production build.
- Financial failure tests use a local HTTP server, including lost create/line
  responses and replayed/out-of-order webhooks. No Stripe account was contacted.

The existing frontend bundle-size and CDK deprecation advisories remain. Two
pre-existing whitespace warnings in unrelated frontend files were left untouched.
