# Runway

Connect a GitHub repo, get `https://your-app.sandbox.fufild.com`. Runs on a
dedicated sandbox AWS account on ECS Fargate, with builds, secrets, scanning,
and networking already set up the way infosec wants them.

This is Fufild's replacement for Railway, Vercel, and Netlify for anything
that isn't production. It is **not** for production data.

## Layout

| Directory | What | Stack |
|---|---|---|
| `infra/` | Core AWS stacks: VPC, ECS cluster, ALB, Postgres, bastion | Go + CDK |
| `api/` | Control plane: GitHub App webhooks, builds, per-app stacks, JSON API | Go, stdlib |
| `web/` | The UI | React + Vite + TypeScript |
| `builder/` | CodeBuild spec that turns a commit into a scanned image | Buildpacks + Trivy |
| `docs/` | [Architecture and decisions](docs/ARCHITECTURE.md) | |

## Develop

```bash
make test        # api tests, infra build, web build
make api         # control plane on :8080 with STAGE=local
make web         # UI dev server on :5173
```

Copy `api/.env.example` to `api/.env` for local values. Secrets never go in
the repo; in AWS they come from SSM.

## Deploy the core infra

```bash
export AWS_PROFILE=fufildSandbox CERT_ARN=arn:aws:acm:...   # wildcard *.sandbox.fufild.com
make synth
make deploy-infra
```

See `docs/ARCHITECTURE.md` for the full picture and the list of things needed
from the account owner before the first deploy.
