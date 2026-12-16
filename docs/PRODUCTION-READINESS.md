# Production-readiness review

Reviewed 2026-09-02, stack by stack against the code in `infra/` and a
live account (read-only API calls, `us-east-1`). The question was: can an
account running this platform hold real data once the "not for production
data" banner is gone?

Short answer: the platform-level controls are sound (no public IPs but the
ALB and NAT, TLS 1.3 only, secrets only in SSM, one enumerated task role,
per-app roles that cannot see each other, Trivy on every image, GuardDuty
on, an org CloudTrail). Three things needed fixing in the stacks, and a
handful of account-level settings sit outside CDK and need an admin once.

## What changed in this pass

Everything below is in the working tree, uncommitted. `infra/` changes make
CI run a full `cdk deploy`; the `api/` and `web/` changes roll the control
plane. Nothing is deployed until it is pushed.

| Area | Change | Why |
|---|---|---|
| `data` | Multi-AZ on; backups 7 → 14 days; `rds.force_ssl=1` parameter group; Postgres log exported to CloudWatch (30 days); tags copied to snapshots | One instance holds every app's data. Snapshot-on-delete and deletion protection were already set. |
| `network` | VPC flow logs (all traffic) and Route 53 Resolver DNS query logs to CloudWatch, 90 days; the control plane joins them per app on a new Egress tab | Egress evidence: which hostnames and endpoints each app's tasks talked to. GuardDuty reads flow logs through its own channel; these copies are ours. |
| `edge` | ALB deletion protection; access logs kept 90 days instead of 30 | Every hostname resolves to this one ALB. |
| `dex` + `control-plane` | The Dex gRPC port was open to the whole VPC CIDR. It is now reachable only from the control plane's security group (the rule is added by the control-plane stack, same pattern as the database SG). | The gRPC API is plaintext and unauthenticated; anything that could reach it could rewrite the OAuth client every gated app signs in through. App tasks share the VPC. |
| `dex`, `control-plane`, per-app template | `MinimumHealthyPercent` 0 → 100 | A roll no longer stops the only task before the replacement is healthy. Apps stop going dark on every push. |
| `bastion` | Instance role and developer group explicitly denied `/{platform}/{stage}/control-plane/*` (GitHub App key, Google client secret, session secret); instance role's Secrets Manager grant narrowed from the whole prefix to the RDS admin secret | A shell on the bastion never needs those. |
| per-app template | App buckets versioned, old versions expire after 30 days; the task role cannot delete versions | A delete or overwrite from the Storage tab or a buggy app can be undone. The control plane's empty-and-delete now walks versions. |
| control plane | SQL console statements: text kept 90 days then redacted from `audit_log` (`sqlRedacted: true`), SHA-256 kept forever; sweep every 6 h | Literals in ad-hoc SQL can carry customer data. |
| wizard | Turning on "Add a Postgres database" turns on "Require sign-in" unless the user had already set it | An app with its own data defaults to gated. Still one click to opt out. |

### What the push will do

- RDS: converting to Multi-AZ is an in-place modify (10–15 min, one short
  I/O pause when the standby syncs). The parameter group swap only carries a
  dynamic parameter, so no reboot. All current clients already use
  `sslmode=require`, so nothing should break; if something does, it is a
  client that was silently unencrypted.
- Dex: the dex stack deploys before the control-plane stack, so between the
  two the control plane cannot reach Dex gRPC. The 2-minute re-sync loop
  heals it once the control-plane stack lands; existing ALB sessions are
  unaffected.
- Apps: the template changes (versioning, min-healthy 100) apply to each app
  on its next deploy, not immediately.

## Stack by stack

### `{platform}-{stage}-network`

Good: 10.50.0.0/16, three AZs, isolated subnets for RDS, S3 gateway
endpoint, no interface endpoints by measurement. Added flow logs and DNS
query logs (see "Egress evidence" below).

Open, decision: **one NAT gateway.** Ingress is multi-AZ (the ALB), but all
egress (apps calling out, ECR pulls, SSM, CloudWatch) goes through one NAT
in one AZ. If that AZ has a bad day, tasks in the other AZs cannot pull
images or reach AWS APIs, and running apps lose outbound access. A second
NAT is ~$33/mo. Recommendation: accept for now, revisit if an app becomes
customer-facing.

### `{platform}-{stage}-platform`

Good: Container Insights on, FARGATE and FARGATE_SPOT capacity providers.
CDK warns that `ContainerInsights` is deprecated in favor of
`ContainerInsightsV2`; the enhanced tier costs more, leave as is.

### `{platform}-{stage}-cert`

Good: DNS-validated wildcard, retained on delete, auto-renews while the
validation CNAME stays at the DNS provider. Nothing to do.

### `{platform}-{stage}-edge`

Good: TLS 1.3 policy, HTTP→HTTPS, malformed headers dropped, desync
mitigation defensive, access logs on, 404 default so unknown hosts get
nothing. Added deletion protection and 90-day logs.

Open, decision: **no WAF.** A public ALB fronting vibe-coded apps is the
obvious place for AWS WAF (IP reputation list, known-bad-inputs, a per-IP
rate limit; roughly $10/mo). The Common Rule Set was deliberately not
proposed: its SQLi rules would block the Database tab, which POSTs SQL text
to the control plane. Recommendation: add WAF with the two managed lists plus
a rate rule in COUNT mode first, then switch to BLOCK after a week of logs.

### `{platform}-{stage}-data`

Good: isolated subnets, encrypted at rest, deletion protection, final
snapshot on delete, admin secret in Secrets Manager, per-app `DATABASE` and
`ROLE` with `REVOKE CONNECT FROM PUBLIC` so apps cannot reach each other's
databases. Added Multi-AZ, TLS enforcement, 14-day backups, log export.

Open, decision:

- **Encryption key is the AWS-managed `aws/rds` key**, not a customer-managed
  key. Moving to a CMK means snapshot → copy with new key → restore, i.e. a
  new endpoint and a maintenance window. A CMK buys key-policy control and
  the ability to revoke; it does not change the encryption. Recommendation:
  not worth the migration yet; do it if the account ever hosts regulated
  data.
- **Admin secret is never rotated** (Secrets Manager rotation is off). The
  control plane reads it at boot. Rotation needs a Lambda and a control-plane
  restart hook. Recommendation: rotate by hand once a year via the console;
  automate only if audit asks.
- `t4g.micro` with 20 GB autoscaling to 100 GB is fine for now. Performance
  Insights is not offered on this class.

### `{platform}-{stage}-bastion`

Good: private subnet, no ingress rules, SSM Session Manager only, IMDSv2
required, ARM AL2023. Narrowed what its role and the developer group can
read (above).

Open: developers in the `{platform}-bastion-users-{stage}` group can read every
app's parameters under `/{platform}/{stage}/apps/*`, including `DATABASE_URL`.
That is what a DB tunnel needs, and group membership is admin-controlled, so
it is acceptable; just know that adding someone to that group hands them
every app's secrets. The group currently has no members.

### `{platform}-{stage}-oidc`

Good: trust is scoped to this repository (`GITHUB_ORG/GITHUB_REPO`) on `main` or the `sandbox`
environment, one-hour sessions. The role has `AdministratorAccess`, which a
CDK deployer needs. Nothing to do.

### `{platform}-{stage}-build`

Good: Trivy HIGH/CRITICAL fails the build, builds run outside the VPC,
per-build GitHub token read from SSM (never an env var), 30-minute timeout,
three concurrent builds, two-week logs, control-plane repo keeps 20 images.

Open, minor: the `{platform}/control-plane` and `{platform}/dex` repos are
tag-mutable because CI pushes `:latest`; app repos are immutable. The
services pin a commit SHA tag, so `latest` is a convenience only. The
`{platform}/dex` repo (created by CI, not CDK) has no lifecycle policy, so it
grows by one image per deploy. Registry scanning is BASIC; enhanced
(Inspector) scanning is ~$0.09/image and would give continuous rescans.

### `{platform}-{stage}-dex`

Good: Google connector with `hostedDomains` pinned, client secret generated
and retained, no static clients, ECS Exec off. Fixed the gRPC exposure and
the roll gap (above).

Open: Dex uses in-memory storage, so a task replacement drops its signing
keys and every gated app's session cookie becomes invalid (users sign in
again). The 2-minute re-sync recreates the client. Acceptable for a
one-task broker; a Postgres backend on the platform's instance would fix it
if it becomes a complaint.

### `{platform}-{stage}-control-plane`

Good: enumerated task role, separate CloudFormation service role that can
only touch `{platform}-app-*` resources, `iam:PassRole` conditioned on
CloudFormation, read-only root filesystem, distroless image, ECS Exec off,
health checks. Fixed the roll gap.

Open: by design this role can read every app's secrets under
`/{platform}/{stage}/apps/*` (it writes them and the Database tab uses them). It
is the widest role in the account, and it is what a compromise of the
control plane would hand over. Nothing to change; it is why the control
plane is the only thing with AWS credentials and why its dependencies are
stdlib-only.

### Per-app stacks (`{platform}-app-*`, synthesized by the control plane)

Good: security group admits only the ALB, task role empty unless storage is
attached, execution role reads only its own SSM prefix, Spot, circuit
breaker, no public IP, ECS Exec off, log retention set, sign-in via ALB
`authenticate-oidc` with the secret as a dynamic reference. Added bucket
versioning and zero-downtime rolls.

~~Open, decision: sign-in is a UI default, not a server rule.~~ Closed on
2026-09-03: every web app requires sign-in unless an admin makes it public
(`requireAuth: false` is `403` for members at creation and in Settings,
`airstrip.json` cannot turn it off, and each public app is an `app.public`
audit row).

## Egress evidence

What can be logged about traffic leaving an app, from cheapest to most
intrusive:

| Layer | What it shows | Cost | Status |
|---|---|---|---|
| VPC flow logs | Every connection: source task IP, destination IP, port, bytes, accepted or rejected. No names. | Cents/month at this size | On, 90 days |
| Resolver DNS query logs | Every name a task looked up, when, and what it resolved to. Attributable by source IP. | Cents/month | On, 90 days |
| Egress tab (control plane, admins only) | The two logs joined on the app's task addresses: hostnames with lookup counts, endpoints with bytes, per app, 1h to 7d. App owners never see it. | Logs Insights, ~$0.005/GB scanned per query | Built |
| Egress proxy (Squid/Envoy) with `HTTP_PROXY` injected into tasks | Full URL for plain HTTP; for HTTPS only the `CONNECT host:port` line. Can also deny by hostname. | ~$10/mo on Fargate, plus every app must honor the proxy variables | Not built |
| TLS interception (proxy with its own CA) | Paths and bodies inside HTTPS. | Breaks certificate pinning, needs the CA in every image, and turns the proxy into a place where everyone's plaintext exists | Not recommended |
| Network Firewall with SNI logging | Hostname per TLS connection even without DNS, and can block. | ~$300/mo | Not worth it here |

So: hostnames and endpoints yes, paths inside HTTPS no. For "did this app
send data to X", hostname plus bytes is the useful evidence anyway. Ingress
is already covered end to end by the ALB access logs (client IP, host,
path, status, per request, 90 days).

## Account level (outside CDK)

Checked on 2026-09-02. Present and correct:

- GuardDuty enabled with S3 data events, RDS login events, EBS malware
  protection, and no findings.
- CloudTrail: the Control Tower org trail (multi-region, log validation,
  delivered to the org's log archive account). No local trail is needed.
- Bastion IMDSv2 required.
- The account has no IAM users with console passwords.

Missing, and worth an admin's ten minutes. None of these belong in the
stacks; each is one command, run once, as an account admin:

| Gap | Why it matters | Command |
|---|---|---|
| **Root has no MFA** | The account summary reports `AccountMFAEnabled: 0`. If Control Tower created this account, root has no password until someone requests a reset, which is the usual attack path. | Console only: sign in as root, enable a hardware or virtual MFA. Or confirm the org SCP denies root. |
| Two IAM users with long-lived admin keys | `terraform` (key from 2025-03-12, last used 2025-03-16, `AdministratorAccess`; a leftover from the earlier sandbox) and `cdk` (created 2026-09-02, Alex's local profile). Neither is used by CI, which is OIDC. | `aws iam list-access-keys --user-name terraform`; if unused, `aws iam delete-access-key` then `aws iam delete-user`. Consider IAM Identity Center for the `cdk` user. |
| No S3 account-level public access block | Belt and braces over the per-bucket blocks. | `aws s3control put-public-access-block --account-id <account id> --public-access-block-configuration BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true` |
| EBS encryption by default off | Only the bastion has a volume today, but any future instance would be plain. | `aws ec2 enable-ebs-encryption-by-default` |
| No IAM password policy | Irrelevant while there are no console users; cheap to set. | `aws iam update-account-password-policy --minimum-password-length 14 --require-symbols --require-numbers --require-uppercase-characters --require-lowercase-characters --max-password-age 90 --password-reuse-prevention 24` |
| No IAM Access Analyzer | Flags any resource policy that grants outside access (buckets, roles, secrets). Free. | `aws accessanalyzer create-analyzer --analyzer-name airstrip-sandbox --type ACCOUNT` |
| No AWS Config recorder, no Security Hub | Config gives resource history and drift for the account (~$2/mo at this size); Security Hub runs the Foundational Best Practices checks on top of it (~$10/mo). Both are normally Control Tower baselines; their absence suggests this account is not enrolled in an OU with those controls. | Enrol the account in Control Tower, or `aws configservice put-configuration-recorder` + `put-delivery-channel` and `aws securityhub enable-security-hub --enable-default-standards`. |
| ~~No budget or billing alarm~~ | Done in CDK on 2026-09-03: the `billing` stack. Set the `BUDGET_EMAILS` repository variable before the next deploy, then click the SNS confirmation mail. | none |
| No CloudWatch alarms | Nothing pages when the control plane is down, the ALB throws 5xx, or RDS runs out of storage. The Metrics tab shows it, nobody is told. | Suggested first three: `HealthyHostCount` < 1 on the control plane target group, RDS `FreeStorageSpace` < 2 GB, ALB `HTTPCode_ELB_5XX_Count` > 50 in 5 min. Route to the Slack webhook via SNS + a Chatbot, or email. |

## Before opening Airstrip to non-engineers (done 2026-09-03)

- **Plain-English scan failures.** A blocked build says which package, what
  version fixes it, and the command to run (npm, Go, pip, bundler,
  composer, cargo; base-image packages and checked-in secrets get their own
  wording). Findings are stored on the deployment and shown on the
  Deployments tab and in the Slack card.
- **Admin per-CVE allow.** Admin → Allowed vulnerabilities, or "Allow … on
  every app" from the blocked deployment, with a mandatory note; the next
  build reports the finding instead of stopping. Secrets can never be
  allowed. Every allow and removal is audited.
- **Sign-in on by default, public is an admin action.** See above.
- **Deployable repositories come from GitHub.** The customer picks them when
  installing the GitHub App; a repository no installation of the workspace
  can see is refused at planning and at creation. The per-workspace
  repository gate that used to sit in front of this was an internal control
  and was removed.

## Decisions still open

In priority order; each is a cost or product call rather than a defect.

1. WAF in COUNT mode on the ALB (~$10/mo).
2. Second NAT gateway (~$33/mo) for egress redundancy.
3. CloudWatch alarms and where they route.
4. Config + Security Hub, or Control Tower enrolment.
5. ~~Make sign-in a server-side requirement.~~ Done 2026-09-03: on for every
   web app, public is admin-only.
6. `audit_log` row retention. Rows are kept forever; only SQL text is
   redacted at 90 days. A 400-day cap would be the usual baseline.
7. Enhanced ECR scanning, and a lifecycle policy on `{platform}/dex`.
8. CMK for RDS (migration needed), and admin-secret rotation.

## Method

Every stack file under `infra/internal/stacks/` and the per-app template in
`api/internal/stacktemplate/` were read in full; the synthesized templates
before and after this pass were diffed with `cdk synth`. Account state was
read with `aws sts / guardduty / cloudtrail / configservice / securityhub /
accessanalyzer / kms / s3control / ec2 / iam / rds / secretsmanager / ecr /
elbv2 / wafv2 / cloudformation / budgets / cloudwatch / backup` describe and
list calls only. Nothing was changed in the account.

## Edge cutover (2026-09-05, not yet deployed)

ADR 0001 is built (`docs/adr/0001-runtime-selection.md` §12). Deploying it
is a DNS cutover: the `cdn` stack, `alb.{BASE_DOMAIN}` → the ALB, and the
wildcard CNAME moved from the ALB to the connection group's routing
endpoint. Custom domains are unserved between the move and their
certificates issuing through the edge. The ALB security group should then
be narrowed to CloudFront's origin-facing prefix list (not done in code:
it needs a context lookup at synth). Four things are unverified until a
real deploy and are listed at the end of the ADR.
