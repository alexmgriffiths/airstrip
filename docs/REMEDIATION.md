# September 2026 review follow-up

Implemented in the working tree; not deployed to AWS. Product work remains in
[PRODUCT-GAPS.md](PRODUCT-GAPS.md). These changes require a coordinated rollout.

## Confirmed defects addressed

| Finding | Change | Regression evidence |
|---|---|---|
| 1. Shared build credentials (P0) | A separate expiring IAM role per build; exact app ECR repository, app artifact prefix, app `v2` cache prefix, own GitHub token and staged variables. Mirrors and `_platform` are read-only. The default project role has no source/artifact/cache/ECR privileges; local Docker cache is disabled. | Scoped policy allow/deny tests; synthesized project policy inspected. |
| 2. Lambda URL 403 | Both `InvokeFunctionUrl` and URL-restricted `InvokeFunction` permissions on template URLs and release aliases. | Template assertions; alias preparation code. |
| 3. Stripe CSP | Script, frame and connection directives admit the Stripe endpoints used by Elements. | HTTP middleware test. |
| 4. Missing build variables | Variables accepted for static apps and staged as individual SSM SecureStrings for every build. Node builds and buildpacks receive values; Docker exposes BuildKit secrets and public build args. | Variable staging and shell transport tests, including quotes, newlines and shell metacharacters. |
| 5. Overlapping workers/admission | Database partial unique index plus transactional admission; per-app PostgreSQL advisory ownership, cancellation on lost connection, fresh deployment read under lock. Migrations are serialized too; deployment completion, supersession and applied stack shape commit atomically. | Concurrent PostgreSQL admission, worker-lock and migration tests; atomic completion test. |
| 6. ECS rollback/cancel | Persist exact target and previous task definitions; a restored previous PRIMARY cannot report the release live. Direct cancellation restores the previous task definition and remains unfinished until healthy. Retry does not force another ECS deployment. | Rollback and cancellation regressions. |
| 7. Incompatible artifact reuse | Build identity includes runtime, builder, framework, commands, output, root, static mode, variable revisions and builder contract version. Legacy artifacts are rebuilt for settings changes. | Runtime/command/output/variable identity tests. |
| 8. In-place HTTP function updates | Prepare immutable Lambda versions and aliases with their own URLs, probe the candidate server, then publish hosts/assets/release in one KVS hostname batch. Retain recent versions for rollback. | Failed candidate leaves old pointer intact; Lambda code/config waiters; wrapper tests. |
| 9. Lost settings | Persist build inputs and rollout app snapshot/configuration hash. Reconcile desired settings after the active deployment finishes; variable changes rebuild public assets. | Settings changed during rollout enqueue a subsequent build. |
| 10. Cache/release consistency | Serverless cache keys include release identity and Next RSC/router headers. Hashed asset folders have retained stable object paths. Container CDN caching is disabled. | Executed edge-router tests and synthesized cache policies. |
| 12. SPA/dynamic routing | Exact build file manifest distinguishes assets from client/server routes; dotted client paths and trailing slashes use SPA fallback. Generic extension behaviors removed. | Executed CloudFront source tests for SPA, sitemap, PDF, image and asset routes. |
| 13. Shared origin key | Independent per-app SSM origin keys, excluded from build variables; no shared Secrets Manager read permission. HTTP wrappers fail closed. | Missing/foreign key wrapper tests; template policy assertions. |
| 11. Usage overcount/repricing | Receipt per workspace/app/completed UTC hour makes restarts and replica overlap idempotent. CPU joins the daily aggregation key, preserving earlier prices. | Concurrent PostgreSQL interval writes and same-day resize test. |

AWS behavior references: [Lambda URL permissions](https://docs.aws.amazon.com/lambda/latest/dg/urls-auth.html),
[CodeBuild log stream prefixes](https://docs.aws.amazon.com/codebuild/latest/APIReference/API_CloudWatchLogsConfig.html),
[CloudFront origin modification](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/helper-functions-origin-modification.html),
[OpenNext routing and cache keys](https://opennext.js.org/aws/reference-implementation),
and [Stripe CSP requirements](https://docs.stripe.com/security/guide).

## Rollout requirements

1. Schedule a maintenance window for existing serverless apps and stop accepting
   builds. Drain or stop existing CodeBuild jobs and deployment operations. Old
   control-plane replicas must not keep running workers during this schema and
   permission transition.
2. Before migration `0024`, check for multiple unfinished deployments per app:
   `SELECT app_id, count(*) FROM deployments WHERE finished_at IS NULL GROUP BY app_id HAVING count(*) > 1;`
   Resolve each against its actual AWS operation. The migration deliberately
   fails rather than discarding a running deployment. Existing usage that was
   already duplicated or repriced cannot be reconstructed by this migration.
3. Deploy the build stack (revokes the shared role; disables host caches), CDN
   stack (new router/cache policies and platform wrapper assets), and control-plane
   IAM permissions. Start the updated control plane and apply the migration.
   Do not resume builds on old replicas: they cannot supply scoped build roles.
4. Rebuild existing static/serverless apps with the new builder. New artifacts
   include `routes.json`; new serverless releases include alias hosts and app keys
   in KVS. Legacy static entries retain basic compatibility. Legacy serverless
   entries fail closed under the new router until rebuilt, which is why the
   maintenance window is required. A restart alone does not migrate live releases.
5. Run AWS smoke tests before customer builds: a hostile test build must fail to
   read another build token, mutate the mirror or wrappers, or read/write another
   app's cache. Exercise fresh static/Next/container deploys, failed health checks,
   cancellation, settings during rollout, HTML versus RSC cache responses, old
   chunk requests, Stripe Elements, and pause/direct-origin isolation.
6. Resume builds after those checks. Old shared cache objects are deliberately
   ignored; audit any images, wrappers or artifacts previously writable by the
   shared role before treating them as trusted. Remove obsolete unqualified URL
   access and the retained legacy origin-secret resource after migration, where
   appropriate; new releases do not use that secret.

## Follow-up implementation

The release/configuration, retention and billing follow-ups were subsequently
implemented locally on 2026-09-06. See
[BILLING-AND-RELEASE-SAFETY.md](BILLING-AND-RELEASE-SAFETY.md) for behavior and
remaining provider-metering gaps, and [LAUNCH-GAPS.md](LAUNCH-GAPS.md) for status.
All direct AWS/Stripe environment checks remain deferred in their own file:
[AWS-VALIDATION-GAPS.md](AWS-VALIDATION-GAPS.md).

## Local verification completed

- Full API suite with `go test -race -p 1 ./...`, including store, HTTP and
  provisioning integration tests on an isolated PostgreSQL 16 container.
- API and infrastructure `go vet`; API formatting check.
- Infrastructure Go tests, including execution of the actual CloudFront router
  source and buildspec shell/variable transport checks.
- CDK synthesis of all configured stacks using placeholder account and domain
  values; inspected default build role and serverless cache policy output.
- Seven serverless wrapper tests and init-module syntax check.
- Frontend TypeScript and Vite production build. Vite reports its existing
  bundle-size advisory. The temporary database container was removed afterward.
