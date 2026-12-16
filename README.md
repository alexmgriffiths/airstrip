# Airstrip

Connect a GitHub repo, get `https://your-app-7f3k.airstrip.test`. Runs in one
AWS account on ECS Fargate, with builds, secrets, scanning, and networking
already set up the way a security team wants them.

Airstrip is a self-hosted deploy platform: the Railway / Vercel / Netlify
experience for a team's own AWS account. Each customer team works in a
workspace; every app, member and audit row belongs to one.

## Layout

| Directory | What | Stack |
|---|---|---|
| `infra/` | Core AWS stacks: VPC, ECS cluster, ALB, Postgres, bastion | Go + CDK |
| `api/` | Control plane: GitHub App webhooks and sign-in, builds, per-app stacks, JSON API | Go, stdlib |
| `web/` | The UI | React + Vite + TypeScript |
| `builder/` | CodeBuild spec that turns a commit into a scanned image | Buildpacks + Trivy |
| `docs/` | [Architecture and decisions](docs/ARCHITECTURE.md), [API](docs/API.md) | |

## Local development

Three commands, nothing in AWS:

```bash
make dev-setup             # services, api/.env, web dependencies (first time)
make api                   # control plane on :8080 (STAGE=local, no AWS)
make web                   # UI on :5173, proxying the API
```

`make dev-setup` starts Postgres, Jaeger and Flipt, copies `api/.env.example`
to `api/.env` if it is missing, and installs the web dependencies. `make api`
loads `api/.env` itself, so there is nothing to source. Secrets never go in
the repo; in AWS they come from SSM.

| What | Where |
|---|---|
| UI | http://localhost:5173 |
| API | http://localhost:8080 (`/api/v1/meta` shows the flags in effect) |
| Traces (Jaeger) | http://localhost:16686 |
| Feature flags (Flipt) | http://localhost:8081; toggle a flag in the UI and the control plane sees it on the next request, over OFREP (see `dev/README.md`) |
| Postgres | `postgres://postgres:airstrip@localhost:55432/airstrip` |

### Creating the GitHub App

GitHub will not accept a webhook on localhost, so the App is created through
a tunnel that serves the UI and the API on one public address:

```bash
make tunnel                       # ngrok on the UI port; NGROK_DOMAIN=x.ngrok.app pins it
# put the address in api/.env as PUBLIC_URL, then restart make api
open $PUBLIC_URL/setup/github     # ?org=NAME to own it with an organization
```

The App is created public, so any organization or account can install it;
that is what lets customers other than you use the platform. Add your GitHub
login to `OPERATOR_GITHUB_LOGINS` before signing in to land as an operator.
A workspace installs the App from Workspace → GitHub, and an installation
made straight from the App's page on GitHub attaches to the workspace of
whoever is signed in.

`make dev-logs` follows the services, `make dev-down` stops them and `make
dev-reset` also drops the database. `docker compose --profile full up -d`
runs the control plane in a container too, built from the root Dockerfile.

For pure UI work nothing needs to run: `cd web && npm run dev:mock` answers
from an in-memory mock API, and `npm run storybook` shows every component
in isolation.

```bash
make test        # api tests, infra build, web build
```

## Deploy the core infra

```bash
export AWS_PROFILE=<your profile> BASE_DOMAIN=airstrip.example.com
export CERT_ARN=arn:aws:acm:...   # optional: an existing wildcard *.airstrip.example.com certificate
make synth
make deploy-infra
```

See `docs/ARCHITECTURE.md` for the full picture and `infra/README.md` for
the first-deploy steps.
