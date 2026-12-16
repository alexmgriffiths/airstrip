# Local development services

`docker-compose.yml` at the repo root runs the three things the control
plane needs on a laptop: Postgres, Jaeger and Flipt. Start them with
`make dev-up`, then run the control plane on the host with `make api` and the
UI with `cd web && npm run dev`. `make dev-reset` throws the database (and
the flags) away.

## Feature flags: Flipt

Flipt serves the flags, with a web UI at http://localhost:8081 (no sign-in;
the REST API and the OFREP endpoint are on the same port). On first start
the one-shot `flipt-seed` service imports `dev/flags.yaml`: every key from
the registry in `api/internal/features/features.go` (`app-sign-in-gating`
off, the rest on) into the `default` namespace. The import skips flags that
already exist, so a restart never undoes a toggle; `make dev-reset` drops
the volume and re-seeds from the file.

To flip a flag, open the UI, pick the flag and toggle **Enabled**. The
control plane evaluates over OFREP on every request (no cache, no poll), so
the next `GET /api/v1/meta` reflects it within seconds. No restart, no
rebuild. Adding a flag to the registry means adding it to `flags.yaml` too
(and re-seeding, or creating it in the UI); a registered flag Flipt does not
know gets its registry default.

The control plane uses Flipt whenever `OFREP_URL` is set (see
`api/.env.example`; `OFREP_HEADERS=X-Flipt-Namespace=default` names the
namespace). Without it, flags come from the registry defaults plus the
`FEATURE_FLAGS` environment override, as before.

Check what Flipt is serving without the control plane:

```bash
curl -s localhost:8081/api/v1/namespaces/default/flags | jq '.flags[] | {key, enabled}'
curl -s -X POST localhost:8081/ofrep/v1/evaluate/flags/app-sign-in-gating \
  -H 'content-type: application/json' -d '{}'
```

## Traces: Jaeger

The control plane exports over OTLP/HTTP to `http://localhost:4318`. Open
http://localhost:16686 and pick the `airstrip-control-plane` service (the
UI's browser spans arrive as `airstrip-web` once you are signed in). Jaeger
keeps traces only: the metric and log exports are refused, and the control
plane logs a `failed to upload` line for each attempt. That is expected.

## Postgres

`postgres://postgres:airstrip@localhost:55432/airstrip?sslmode=disable`, on
port 55432 so it never collides with a Postgres already on 5432. The same
server on database `postgres` is the admin connection the provisioner uses
to create app databases.
