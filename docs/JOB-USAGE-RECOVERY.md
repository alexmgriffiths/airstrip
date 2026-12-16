# Durable job usage capture

Implemented locally on 2026-09-07. No AWS account was inspected or changed.

## Capture and accounting

The platform CDK stack captures `STOPPED` ECS task events whose group starts with
`job:` in this account, region and cluster. EventBridge sends them to an encrypted
SQS queue with 14-day retention, a five-minute visibility timeout and a dead-letter
queue after eight failed receives. EventBridge delivery failures also go to the
dead-letter queue after its retry policy expires. A 365-day EventBridge archive
supports recovery beyond queue retention. Queues and the archive use `RETAIN`.

Backlog age and dead-letter alarms notify the existing billing SNS topic. Its
email subscriptions still need confirmation in the future environment. CDK passes
`JOB_USAGE_QUEUE_URL` and `ECS_CLUSTER_ARN` to the control plane and grants only
consume access to that queue. The queue's EventBridge send grant is restricted to
the capture rule; customer execution/build roles receive no new permissions.

The consumer verifies event origin, cluster, task ARN and task-definition family,
then commits sanitized task evidence and the usage observation in one PostgreSQL
transaction before acknowledging the message. A failed database write leaves the
message available for retry; a lost acknowledgement safely repeats the same task
observation. Malformed or unassignable events do not block the rest of a batch.
Conflicting terminal evidence requires reconciliation rather than silently
changing a customer's charge.

Migration `0027` captures ownership for existing apps and subsequent app creation
and deletion. Ownership records and task evidence have no deletion cascade.
Infrastructure slugs stay reserved after deletion so a delayed task can never be
charged to a new owner. Display names remain reusable. The existing task poller
and queue consumer use the same `job/{task ARN}` observation identity, including
observations recorded by the earlier poller.

The database retains only task ARN, CPU and task timestamps as evidence, plus
app/workspace attribution. Raw ECS events may contain environment overrides;
they are not logged or copied into the database. The AWS queue/archive retain
the original events, so access to them must remain restricted to operators and
the consumer.

## Remaining limits

- This records executed job vCPU seconds using actual task CPU allocation. It
  does not yet reconstruct the provider's full bill: image-pull time, billing
  minimums, memory, storage and transfer are separate gaps. Never-started tasks
  have zero execution usage, not an assertion of zero AWS cost.
- Jobs spanning a month or price change currently use the start timestamp and
  rate for the whole execution interval. Split interval accounting and migration
  of earlier observations remain required before pricing this category.
- Ownership missing before adoption cannot be reconstructed automatically.
  Events with unknown ownership or a task created after recorded app deletion
  require reconciliation; they are never discarded as zero usage.
- Beyond queue retention, recovery requires archive replay. It is not automatic.
  Nothing can reconstruct events from before capture was installed or beyond
  archive retention. General deleted-resource inventory and custom-domain
  ownership history are still separate work.
- Late usage can survive workspace deletion as evidence, but billing/customer
  closure must still account for unresolved provider windows before commercial
  collection is enabled.

## Future environment procedure

1. Apply migration `0027`, deploy the platform capture resources, then the control
   plane consumer. Confirm billing-topic subscriptions and inspect the alarms.
   This is a future procedure, not authorization to run it now.
2. Run scheduled and manual jobs while the control plane is unavailable long
   enough for ECS stopped-task listings to lose those jobs. Restart the consumer
   and compare execution totals and task identities with recorded task evidence.
3. Repeat event delivery and simulate lost acknowledgements; each task must
   still contribute exactly once. Delete an app after a task was created and
   verify delayed evidence remains assigned to its original workspace.
4. For dead letters, identify whether delivery, parsing, ownership, or persistence
   failed. Fix the cause before redrive. Do not purge unresolved billing evidence.
5. For a gap beyond queue retention, replay the relevant archive time range to
   the original bus, restricting replay to the job-usage rule ARN emitted by CDK.
   Allow archive ingestion to settle before replay; compare task counts/totals
   and investigate unmatched evidence before freezing affected invoices.

## Local verification

PostgreSQL tests exercise deletion, concurrent replay, atomic rollback, historical
poller deduplication, conflicting evidence, reserved slugs and never-started tasks.
Consumer tests cover envelope/ARN validation, failed persistence, lost acknowledgements
and poison-message isolation. CDK template assertions cover retention, encryption,
matching, retry/dead-letter configuration, permission scope and alarm actions.

Provider contracts: [ECS task event schema](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/ecs_task_events.html),
[EventBridge archive and replay](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-archive.html).
