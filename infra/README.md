# infra

Core AWS stacks for the Runway platform, in CDK (Go). Deployed once per
account by an admin or by the `deploy` workflow. Everything an app needs is
published to SSM under `/runway/sandbox/...` (`internal/outputs/ssm.go` is the
contract).

Cloned from `lisic-infra`, renamed, and changed in these ways: single
`sandbox` stage, VPC 10.50.0.0/16, the wildcard certificate has its own stack,
no Redis, no per-tenant placeholders, plus four new stacks (`oidc`,
`build`, `dex`, `control-plane`).

## Stacks, in deploy order

| Stack | Contents |
|---|---|
| `runway-sandbox-network` | VPC, public / private / isolated subnets, one NAT, S3 gateway endpoint, VPC flow logs and Route 53 Resolver DNS query logs (both to CloudWatch, 90 days; the egress evidence behind the Egress tab). No interface endpoints (NAT carries the few MB/day of AWS API traffic) |
| `runway-sandbox-platform` | ECS cluster `runway-sandbox`, Cloud Map namespace |
| `runway-sandbox-cert` | Wildcard ACM certificate for `sandbox.fufild.com` + `*.sandbox.fufild.com`, DNS-validated, retained on delete. Free. |
| `runway-sandbox-edge` | Internet-facing ALB (deletion-protected), HTTP→HTTPS, HTTPS listener with the imported `*.sandbox.fufild.com` cert, 404 default, access logs kept 90 days |
| `runway-sandbox-data` | Postgres 16 `t4g.micro`, Multi-AZ, isolated subnets, encrypted, TLS required (`rds.force_ssl`), 14-day backups, final snapshot on delete, deletion protection, Postgres log to CloudWatch (30 days). SG has no ingress of its own |
| `runway-sandbox-billing` | Monthly cost budget + SNS topic `runway-sandbox-billing`; alerts at 50%, 80%, forecast 100%, actual 100%. Emails from `BUDGET_EMAILS` are subscribed (each must click the confirmation mail once) |
| `runway-sandbox-bastion` | AL2023 `t4g.micro`, SSM Session Manager only, developer IAM group for DB tunnels |
| `runway-sandbox-oidc` | GitHub OIDC provider and `GitHubActions-runway-sandbox` role for this repo's CI |
| `runway-sandbox-build` | CodeBuild project running `builder/buildspec.yml`, its role (push to `runway/*` ECR, read build tokens), log group, a per-app buildpack cache bucket (30-day expiry), and the `runway/control-plane` ECR repo |
| `runway-sandbox-dex` | Dex OIDC broker (Fargate) at `dex.sandbox.fufild.com` (rule priority 2), federating to Google. Cloud Map registered for in-VPC gRPC (reachable only from the control plane's security group; the rule is added by the control-plane stack), a retained Secrets Manager client secret, in-memory storage. Its `runway/dex` ECR image is created and pushed by CI, not CDK |
| `runway-sandbox-control-plane` | Fargate service at `runway.sandbox.fufild.com` (rule priority 1), enumerated task role, and the `runway-sandbox-app-stack-role` CloudFormation service role used for per-app stacks |

`cdk deploy --all` orders them by their references.

## First deploy

```bash
export AWS_PROFILE=fufildSandbox AWS_REGION=us-east-1
export CDK_DEFAULT_ACCOUNT=<sandbox account id> CDK_DEFAULT_REGION=us-east-1

make bootstrap                      # once per account/region
./scripts/bootstrap-params.sh create   # placeholder SecureStrings the control plane reads
make deploy                         # all stacks
```

The deploy pauses at the `cert` stack until the ACM validation CNAME exists
in Cloudflare (DNS only / gray cloud). Fetch it with:

```bash
ARN=$(aws acm list-certificates --query "CertificateSummaryList[?DomainName=='sandbox.fufild.com'].CertificateArn" --output text)
aws acm describe-certificate --certificate-arn "$ARN" --query 'Certificate.DomainValidationOptions[0].ResourceRecord'
```

One record validates both the apex and the wildcard, and ACM renews the
certificate automatically while it stays in place. To import an existing
certificate instead, export `CERT_ARN` before deploying.

Then:

1. Point a wildcard CNAME `*.sandbox.fufild.com` at the ALB DNS name from the
   edge stack output. DNS only (gray cloud) in Cloudflare.
2. Create a Google OAuth client (web application) with two authorized redirect
   URIs: `https://runway.sandbox.fufild.com/auth/callback` (the control plane's
   own sign-in) and `https://dex.sandbox.fufild.com/callback` (the Dex broker,
   shared by every app that requires sign-in). Store its id and secret with
   `./scripts/bootstrap-params.sh set GOOGLE_CLIENT_ID` and
   `... set GOOGLE_CLIENT_SECRET`.
3. Push the control plane image to the `runway/control-plane` repo (the
   `deploy` workflow does this; by hand, `docker build --platform linux/amd64`
   then push with the tag you pass as `IMAGE_TAG`) and deploy the
   control-plane stack with that `IMAGE_TAG`.
4. Sign in as the first user (they become admin), open
   `https://runway.sandbox.fufild.com/setup/github`, and click through. The
   GitHub App credentials land in SSM automatically. Restart the service once
   more, then install the app on the `fufild` org from the link shown.

## Environment variables the stacks read

| Variable | Default | Purpose |
|---|---|---|
| `STAGE` | `sandbox` | Stack and parameter prefix |
| `BASE_DOMAIN` | `sandbox.fufild.com` | App hostnames |
| `CERT_ARN` | none | Import an existing wildcard certificate instead of requesting one |
| `IMAGE_TAG` | `latest` | Control plane image tag |
| `GITHUB_ORG` / `GITHUB_REPO` | `fufild` / `runway` | OIDC trust for CI |
| `ALLOWED_EMAIL_DOMAIN` | `fufild.com` | Google SSO restriction |
| `BUILDSPEC_PATH` | `../builder/buildspec.yml` | Inlined into the CodeBuild project |
| `BUDGET_MONTHLY_USD` | `250` | Monthly cost budget line (billing stack) |
| `BUDGET_EMAILS` | none | Comma-separated addresses subscribed to budget alerts; set as the `BUDGET_EMAILS` repository variable for CI |

## Cost floor

Per account, always on: NAT (~$33/mo), RDS `t4g.micro` Multi-AZ (~$30/mo),
bastion (~$7/mo), ALB (~$22/mo), the control plane task (~$18/mo), the Dex
broker task (~$9/mo at 256 CPU / 512 MiB), flow logs and Postgres logs in
CloudWatch (a few $/mo): roughly $125/mo.
Apps run on Fargate Spot and add ~$3/mo each at 256 CPU / 512 MiB.
