# First paid billing contract — draft implementation

User decisions recorded on 2026-09-07: follow Railway's minimum-plus-usage
structure, stop at allowances by default, permit an explicit overage toggle,
suspend immediately on payment failure, and fund temporary replacement capacity
while the previous release remains available. Collection remains disabled.

## Customer charges

- Draft default: **$20 per active workspace month, including $20 of allocated
  compute usage**. This is a minimum, not a fee added to the full compute total.
  Inactive months do not acquire a minimum. Months are calendar months in UTC;
  partial active months currently have the full minimum.
- Containers pay for the applied allocation and replica count, per second at
  the quoted 730-hour monthly rate. Extra memory has a surcharge and the 2-vCPU
  size has an explicit price. Spot interruptions do not change the contracted
  allocation price. Reliable serverless warming retains its existing rate.
- Failed candidate compute and the old generation's drain period are funded by
  Airstrip; the customer ledger switches allocation only on successful publication.
- Overages are **off by default**. With them off, the monetary stopping threshold
  is the included credit. With them on, it is the workspace's chosen dollar cap.
  Turning them off does not erase previously authorized charges.
- Authorization history is evaluated at usage time. Raising a cap does not
  retroactively charge consumption previously absorbed by the platform. Invoice
  calculation applies the original month's credit and subtracts charges already
  frozen, including when observations arrive in a later month.
- No new chargeable provider category may be enabled alongside paid collection
  through a rate override alone. The first contract charges allocated compute;
  the following provider categories have fixed included safety allowances.

The minimum is persisted on initialization and remains editable before collection
starts. After collection starts, changing it requires a subscription migration
rather than silently changing existing terms.
Contract initialization and collection activation share a database lock. Legacy
caps below the minimum must be corrected before monetary overages can be enabled.
All rates are draft defaults; an account cost review and customer-facing terms
must precede enabling collection.

## Included allowances and controls

| Category | Per workspace, per UTC month | Current enforcement and coverage |
|---|---|---|
| Builds | 30 provider build minutes | Stop admission/workloads when recorded usage reaches allowance; CodeBuild has a 30-minute timeout and three concurrent builds globally. Build ownership survives app/deployment deletion. |
| Functions | 100,000 requests and 20,000 GB-seconds | Observe all published generations, including deleted resources; server concurrency follows tier, image/revalidation each reserve 2, warmer 1. GB-seconds use each function kind's memory allocation. |
| CDN response transfer | 10 GiB | Platform and custom hostnames; ownership intervals use request time, not log ingestion time. Does not cover container/function outbound, NAT, cross-AZ or direct origin traffic. |
| Private object storage | 1 GiB × 31 days of byte-seconds | Daily StandardStorage observations; this is an accumulated allowance, not a hard upload or object-size quota. Other storage classes and shared cache/artifact storage remain incomplete. |
| Scheduled jobs | 3,600 vCPU-seconds | Durable terminal ECS evidence, admission/workload suspension and execution timeouts. The legacy interval excludes image-pull time and does not price memory; no provider job charge is enabled. |

Monetary overages do not remove these separate safety ceilings. They are not
promises of unlimited unpriced use. Allowance exhaustion currently pauses the
workspace, rather than only one category. Data is retained on suspension.

The provider worker runs every five minutes over completed hours and revisits
recent windows for late arrivals. One failed app no longer stops collection for
other apps. The billing page exposes reporting checkpoints. When collection is
enabled, reporting more than four hours behind blocks/suspends further use until
reconciled. A caught-up cursor is evidence of a completed query, not proof that
AWS delivered every event; source completeness still needs environment checks.

Signed failed-payment webhooks persist the restriction and invoke suspension in
the same request. Failed cloud operations are retried. Confirmed payment restores
the live release only when no other debt, allowance, cap or cancellation prevents
it. Raising a cap or resolving an allowance still requires explicit resume.
Candidates and retiring generations are stopped; only the applied live release
is resumed.

## Remaining commercial blockers

These are implementation/cost-coverage gaps, separate from deferred AWS testing:

- Complete storage coverage (classes, versions, retained data, shared artifacts,
  dependency/build caches, ISR cache and tag tables). Current storage observations
  cannot enforce a hard byte quota or prevent all retained-data spending.
- Attribute and bound outbound/NAT/cross-AZ traffic and direct origin traffic;
  CDN response logs cover only one part of network cost.
- Bound/log actual CloudWatch ingestion, Logs Insights queries, S3 requests,
  DynamoDB/SQS activity, and abuse. Function concurrency and retention reduce
  exposure but do not impose a total monthly dollar ceiling on these services.
- Admission based on projected near-term consumption would reduce overshoot.
  In-flight builds/jobs and delayed metrics can exceed an allowance before stop
  takes effect. Airstrip absorbs unauthorized dollar overrun; it must budget for
  that exposure rather than bill the customer after the fact.
- Provider corrections that reduce totals are held for reconciliation. Automatic
  credits/refunds, disputes, taxes and transactional customer notices remain open.
- Production database recovery and isolation remain a separate launch gate.

These items mean the complete commercial contract is **not launch-cleared**.
Do not market the current controls as a hard cap on every AWS cost category.
Environment checks belong in [AWS-VALIDATION-GAPS.md](AWS-VALIDATION-GAPS.md).

## Cost sensitivity

Run `python3 dev/billing-cost-model.py`. Edit
[billing-cost-assumptions.json](../dev/billing-cost-assumptions.json) to model
the real customer mix, shared infrastructure, control plane, overlap, payment
costs and an allowance for unattributed/overshoot costs. No free tier is assumed.

The checked-in example assumes $300 shared infrastructure, $100 control plane,
50% of on-demand pricing for Spot, one small container, full included provider
allowances and a $3 per-workspace uncertainty reserve. It yields break-even at
32 workspaces excluding the control plane and 42 including it. Those are outputs
of deliberately editable assumptions, **not a validation of the earlier 25–50
customer estimate**. A $5 minimum and loss of the assumed Spot discount should be
stress-tested before adopting lower prices.

Reference structure: [Railway's billing explanation](https://docs.railway.com/pricing/understanding-your-bill).
Fargate CPU/RAM example inputs come from [AWS Fargate pricing](https://aws.amazon.com/fargate/pricing/);
Lambda example inputs from [AWS Lambda pricing](https://aws.amazon.com/lambda/pricing/).
Build, transfer, storage, payment, shared costs and uncertainty reserves in the
example are planning inputs, not verified account rates. No AWS account was used.
