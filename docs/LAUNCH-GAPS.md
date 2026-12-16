# Launch gaps and priorities

This is the current prioritized backlog, separate from the historical review in
[PRODUCT-GAPS.md](PRODUCT-GAPS.md) and the defect log in
[REMEDIATION.md](REMEDIATION.md).

## Target and execution boundary

The target is a commercial platform for paying production customers across
static/Vite sites, Next.js/serverless applications and containers. Deployment
capability is the foundation, not the completion criterion. Reliability,
recoverability, tenant isolation, defensible billing, support and developer
workflows are part of the product scope.

**AWS implementation is authorized**, including CDK, IAM, AWS clients,
reconciliation workers and operational tooling. Only account access, deployment
and environment validation are deferred until a separate account is available.
An item requiring AWS infrastructure must still be implemented and tested locally;
it must not be parked as a validation-only task.

Track implementation and environment evidence separately. Checked items below
mean implemented with local verification, not deployed or proven in production.

## Production delivery order

| Workstream | Implementation completion criterion | Subsequent environment evidence |
|---|---|---|
| Resource lifecycle | Durable runtime/tier transitions with recovery at every failure boundary; quota reservations; inventory and reconciliation beyond deleted app records. | Failed transitions leave the prior release usable; quotas reject safely; cleanup converges without deleting live resources. |
| Metering and commercial billing | Historical resource/domain ownership, durable task evidence, late-data reconciliation, coverage/freshness reporting, spending admission and suspension; payment recovery and billing adjustments. | Reconcile representative customer invoices to provider evidence across outages/deletion/month boundaries; Stripe test-mode collection and recovery. |
| Production databases | Backup automation, per-customer restore tooling/runbook, enforceable tenant limits and recovery objectives. | Restore drills and concurrent tenant workloads demonstrate recovery and isolation. |
| Operations and performance | Actionable alerts, request/release diagnostics, incident/support procedures, repeatable workload fixtures and deployment timing instrumentation. | Confirm paging and recovery; measure cold/warm latency and cost for each runtime, including OpenNext release provisioning. |
| Competitive developer workflows | Environments/PR previews, GitHub deployment feedback, multi-service projects, workers and private connectivity. | End-to-end onboarding, preview cleanup, multi-service deploy and recovery with representative repositories. |

These are implementation workstreams, not an assertion that the product is
commercially ready. Pricing/terms, tax treatment, support commitments and measured
service objectives also need explicit launch decisions before paid collection.

## Implemented locally

Details and remaining coverage: [BILLING-AND-RELEASE-SAFETY.md](BILLING-AND-RELEASE-SAFETY.md).
Direct cloud checks are separately logged in [AWS-VALIDATION-GAPS.md](AWS-VALIDATION-GAPS.md).

### Remaining release and resource safety

- [x] Snapshot runtime configuration per release; retries reuse the snapshot.
- [x] Keep ISR/revalidation/warming consistent with published HTTP releases.
- [x] Reconcile abandoned build roles, release resources and artifacts beyond
      the latest 200 deployment records.
- [x] Bound routing manifest capacity and retained immutable asset growth.
- [x] Exercise failure/retry/cleanup behavior with local mocks and PostgreSQL.

### Usage, spending controls and billing

- [x] Durable, idempotent usage records with historical prices and partial
      compute intervals; recover after control-plane downtime.
- [x] Add separate provider observations and make unpriced usage explicit.
- [x] Add CDK-managed ECS job-event capture, an encrypted queue/dead-letter queue,
      a replay archive and billing-topic alarms; atomically persist sanitized
      task evidence and usage against ownership that survives app deletion.
      Local replay/concurrency/deletion tests pass; deployment and delivery
      validation remain deferred. See [JOB-USAGE-RECOVERY.md](JOB-USAGE-RECOVERY.md).
- [ ] Complete provider metering coverage: outbound/NAT/cross-AZ egress, all storage classes,
      shared cache/artifact storage, source-completeness evidence and billing-accurate
      job intervals. Runtime/build/domain history, function GB-seconds and recent
      late-window replay are now implemented. Durable job capture is
      implemented; archive recovery and completeness still need environment proof.
- [x] Enforce spending/payment restrictions on ongoing workloads and admissions;
      preserve desired configuration for recovery.
- [x] Persist invoice periods, line items and collection state; reconcile Stripe
      retries, duplicate/out-of-order signed webhooks and payment failures.
- [x] Show usage, invoices and suspension/recovery state in workspace billing.
- [x] Cover financial state transitions using local HTTP mocks and PostgreSQL.

## Remaining in these areas

- [x] Durable compute generations and publication recovery for runtime/tier
      changes; old serving resources drain before cleanup. Local failure/retry tests.
- [x] Regional SSM/Lambda/CloudFormation/Fargate/ALB admission and durable claims;
      orphan discovery with ownership proof or quarantine.
- [x] Draft minimum with included credit, default-off overages, historical charge
      authorization, immediate payment suspension and eligible payment recovery.
- [x] Durable build/runtime/domain ownership; collection continues after deletion,
      accounts for custom-host ownership intervals and replays late windows.
- [ ] Close remaining cost exposure and collection readiness in
      [PAID-BILLING-CONTRACT.md](PAID-BILLING-CONTRACT.md). The draft contract and
      local tests are implemented; complete commercial launch clearance is not.
- [ ] Refunds, disputes, automated credit notes, taxes and customer notifications.
- [ ] Measure the latency/cost of release-owned OpenNext background resources.
- [ ] Perform the separately deferred AWS and Stripe environment checks.

## Other product gaps

| Priority | Gap | Completion criterion |
|---|---|---|
| 3 | Database recovery and isolation | Automated backups, tested single-customer restore and enforceable resource boundaries before production databases. |
| 4 | Environments and PR previews | Independent production/preview variables and resources, preview URLs, GitHub status, cleanup and workspace quotas; static first, then serverless. |
| 5 | Multi-service container workflows | Multiple services from one repository, long-running workers and private connectivity. |
| 6 | Incident debugging | Searchable logs tied to requests/releases; status page and incident communication. |
| Later | Broader platform features | Volumes, additional regions/Git providers, broad autoscaling, permanent free tier, CLI and template marketplace. |

Deployment latency should be measured across cold and warm builds for each
runtime as work progresses. The current static/serverless/direct-ECS paths
supersede the historical assumption that every deployment updates CloudFormation.

## Validation boundary

**AWS code and CDK changes are in scope; direct AWS validation and deployment are
deferred.** Use local unit/integration tests, mock cloud/Stripe endpoints and local
template synthesis. Build the smoke-test harnesses and operational tooling now;
run them against AWS only when separately authorized. Existing rollout notes
describe future deployment requirements, not actions to execute now.
