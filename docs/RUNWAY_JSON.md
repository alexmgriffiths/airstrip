# runway.json

Put a `runway.json` in the root of a repository (or in the root folder you
point Runway at) and Runway reads it in two places, the way `railway.json`
works:

- **When the app is created**, the wizard fills its settings in from the
  file. Everything is optional; the file sets the starting point and the
  person creating the app can still change any of it before pressing Create.
- **On every deployment**, the file is read again at the commit being
  deployed and the app is made to match it. Whatever the file mentions, the
  file owns: change the value in the file and push, and the next deploy
  applies it. Keys the file leaves out are yours to manage in Settings.
  Settings shows which keys the file currently owns; an edit made there to
  one of those is overwritten by the next deploy.

Bad values are ignored one field at a time and shown as warnings (in the
wizard, and as an "applied runway.json" entry in the app's activity), never a
hard stop. Four things the file does not do: change the app's kind, remove a
database or storage (someone has to do that in Settings on purpose), make an
app public (`requireSignIn: false` is ignored with a warning while sign-in is
on; only an admin can turn it off, in Settings), or apply on a rollback,
which reuses an old commit.

Editors autocomplete it from the schema at
`https://runway.sandbox.fufild.com/runway.schema.json`.

## A website

```json
{
  "$schema": "https://runway.sandbox.fufild.com/runway.schema.json",
  "build": { "builder": "buildpacks", "buildCommand": "npm run build" },
  "deploy": { "startCommand": "npm start", "healthPath": "/healthz", "cpu": 512, "memoryMb": 1024, "requireSignIn": true },
  "addons": { "database": true, "storage": { "retentionDays": 365 } },
  "jobs": [
    { "name": "nightly-report", "runs": "0 2 * * *", "command": "npm run report", "timeoutMinutes": 30 }
  ]
}
```

## A scheduled job

```json
{
  "$schema": "https://runway.sandbox.fufild.com/runway.schema.json",
  "kind": "job",
  "deploy": { "startCommand": "python sync.py" },
  "schedule": { "runs": "every weekday at 06:30", "timeoutMinutes": 15 },
  "addons": { "database": true }
}
```

## Keys

| Key | Values | Notes |
|---|---|---|
| `kind` | `web`, `job` | A job has no address; its start command runs on `schedule.runs` and exits. |
| `build.builder` | `buildpacks`, `dockerfile`, `static` | Default: detected from the repo. |
| `build.buildCommand` | string | Buildpacks and static. |
| `build.outputDir` | string | Static sites: where the built files end up. |
| `deploy.startCommand` | string | For a job app, the command the schedule runs. Empty runs the image as built. |
| `deploy.port` | 1024–65535 | Dockerfile apps only. |
| `deploy.healthPath` | starts with `/` | Web apps. |
| `deploy.cpu` | 256, 512, 1024 | |
| `deploy.memoryMb` | 512, 1024, 2048 | |
| `deploy.replicas` | 0, 1, 2 | Web apps. |
| `deploy.requireSignIn` | boolean | Web apps. Sign-in is on for every app; `true` turns it back on, `false` is ignored (making an app public is an admin action). |
| `addons.database` | boolean | Postgres as `DATABASE_URL` (TLS required; the RDS certificate bundle is in the image and `NODE_EXTRA_CA_CERTS` points at it, so Node's `pg` verifies without any setting). |
| `addons.redis` | boolean | Redis sidecar as `REDIS_URL`. |
| `addons.storage` | `true` or `{ "retentionDays": 0 \| 30 \| 90 \| 365 }` | S3 bucket as `S3_BUCKET`; `true` means 90 days; 0 keeps forever. |
| `schedule.runs` | `"every 15 minutes"`, `"every day at 02:00"`, `"every weekday at 06:30"`, `"every monday at 09:00"`, a five-field cron line (UTC), `rate(...)`, `cron(...)` | Job apps. Times are UTC. Shortest interval 5 minutes. |
| `schedule.timeoutMinutes` | 1–360 | Default 60. |
| `jobs[]` | `{ name, runs, command, timeoutMinutes? }` | Web apps, up to 10. Names are lowercase, digits and dashes, up to 20 characters. |

## Inside the container

What Runway sets for a running app, so nothing has to be configured by hand:

| Variable | Value | When |
|---|---|---|
| `PORT` | `8080` | always; listen on it |
| `RUNWAY_APP` | the app name | always |
| `RUNWAY_URL` | `https://{name}.sandbox.fufild.com` | always; the public address, for absolute links and redirects |
| `NODE_ENV` | `production` | always |
| `DATABASE_URL` | `postgres://…?sslmode=require` | database add-on |
| `NODE_EXTRA_CA_CERTS`, `PGSSLROOTCERT` | `/workspace/.runway/rds-global-bundle.pem` | database add-on (buildpack and static builds); Node's `pg` verifies the connection with no setting |
| `REDIS_URL` | `redis://localhost:6379` | Redis add-on |
| `S3_BUCKET`, `S3_REGION` | the app's bucket and region | storage add-on; the task role can read and write that bucket only |
| your variables | from Settings → Variables | as set |

Two things a framework cannot know on its own:

- **The request's own URL is the task's, not the public one.** Inside the
  task a request arrives as `http://localhost:8080/...`, so a redirect built
  from it (`Response.redirect(new URL('/', req.url))`) sends the browser to
  localhost. Redirect with a relative `Location` (`/`), or build absolute URLs
  from `RUNWAY_URL`.
- **Sign-in identity comes in a header.** With sign-in on, the load balancer
  adds `x-amzn-oidc-data` (a signed JWT whose `email` claim is the person)
  and `x-amzn-oidc-identity`; the app never handles passwords.
