# Deferred AWS validation

No AWS inspection, deployment, smoke tests or live Stripe calls were performed
for this implementation. The user explicitly deferred direct AWS validation.
Local template synthesis uses placeholder account/domain values.
CDK and AWS client implementation are authorized; these are deferred execution
checks, not reasons to defer infrastructure code.

These checks require a later, separately authorized environment run:

- Prove hostile builds cannot reach another app's ECR repository, artifacts,
  dependency cache, runtime configuration or GitHub installation token; verify
  role expiration, IAM propagation and orphan-role deletion.
- Exercise new Lambda URLs and both invocation permissions, app origin keys,
  HTML/RSC cache separation, static routing and old hashed chunk requests.
- Deploy and fail two consecutive Next releases. Verify their SSM snapshots,
  cache prefixes, DynamoDB tables, FIFO queues and alias consumers are distinct;
  exercise tag seeding, throttling, dead-letter delivery, warming and rollback.
- Check the packaged OpenNext adapter against real applications. Its current
  version range remains `^3.5`; pin a validated version before a production launch.
- Measure cold/warm deployment latency and per-release resource costs. OpenNext
  now provisions a release resource stack before publication; that adds work to
  deployment and needs measurement against the fast/cheap product goal.
- Verify scheduled jobs, ECS services, all Lambda function kinds and warmers stop
  under billing suspension, remain stopped during control-plane rollouts, and
  recover to the applied shape after explicit resume. Check delayed API effects.
- Exercise cleanup with >200 releases, deletion failures, active aliases,
  immutable assets, background stacks and regional SSM/Lambda/CloudFormation
  quotas. Confirm required control-plane and stack-role permissions.
- Compare observed provider usage to authoritative provider records across a
  month boundary, failed builds, deleted apps, late metrics and controller outages.
- Exercise the CDK job-usage queue, dead-letter alarms and archive replay across
  a control-plane outage, duplicate delivery and app deletion. Confirm the
  consumer can receive/delete only its queue and tenant roles cannot send to it.
  Follow [JOB-USAGE-RECOVERY.md](JOB-USAGE-RECOVERY.md); compare unique task evidence
  with execution totals before enabling customer prices for job usage.
- Use Stripe test mode and its webhook delivery service for card collection,
  invoice finalization, authentication-required payments, dunning and recovery.
  No real charges should be enabled by the environment check.

The historical rollout checklist in [REMEDIATION.md](REMEDIATION.md) remains a
future checklist; it is not permission to execute any of these actions.

## Release generations and paid-contract checks added on 2026-09-07

- Run container→static→serverless→container and Spot→on-demand transitions while
  continuously probing the old release. Inject failures before/after root route
  publication, custom-domain updates, KVS writes and local completion. Interrupt
  the worker and cancel both a new generation and a direct ECS code deployment.
- Verify private candidate rules retain authentication and never claim the public
  hostname. Verify production schedules run only from the stable root and use the
  healthy candidate's task/role/security-group outputs. Confirm storage disable
  waits for the applied change and drain, including re-enable during cleanup.
- Check real quota names/permissions and behavior at SSM, Lambda, CloudFormation,
  Fargate Spot/on-demand and ALB rule/target-group limits. Include recently admitted
  resources, another control-plane replica, external regional usage and delayed
  list results. Quota admission is conservative; it cannot reserve AZ capacity.
- Confirm retirement removes old compute and its auxiliary stacks before releasing
  claims. Delete database records with/without ownership tombstones in an isolated
  test: proven orphans should converge to deletion; unknown ownership is quarantined.
- Verify new/deleted/custom-host traffic uses request time rather than ingestion
  time and is not reassigned after a hostname moves. Replay late observations and
  compare hourly IDs to raw log records. Check auxiliary-function concurrency and
  memory-weighted counters, deleted build recovery and four-hour stale reporting.
- In Stripe test mode, exercise default-off overages, opt-in/opt-out midmonth,
  late observations, minimum credits and rounding. A failed payment must invoke
  suspension immediately; paid recovery must not resume a workspace with another
  restriction or revive a failed/retiring generation.
- Replace the cost model's shared infrastructure, control-plane, payment and usage
  assumptions with measured costs. Stress-test loss of Spot discounts, noisy logs,
  burst transfer, slow shutdown and retained storage. Do not treat sample break-even
  counts as a launch approval or enable production collection during validation.
