# builder

Everything that turns a commit into a scanned image in ECR. Runs inside one
CodeBuild project (`{platform}-{stage}-build`) with a privileged Docker
environment. The control plane starts builds and polls their status; nothing
here has a persistent identity beyond the CodeBuild service role.

## Flow

```
control plane ──StartBuild(env overrides)──▶ CodeBuild
                                              │  clone commit (installation token)
                                              │  BUILDER=dockerfile → docker build
                                              │  BUILDER=buildpacks → pack build (Paketo)
                                              │  BUILDER=static     → pack build with nginx web server
                                              │  trivy image (HIGH/CRITICAL; the workspace's
                                              │    SCAN_VULNERABILITIES / SCAN_SECRETS decide
                                              │    whether a class fails the build)
                                              │  docker push → ECR {platform}/{app}:{sha}
                                              ▼
                              build-result.json {imageUri: "...@sha256:..."}
```

## Why Cloud Native Buildpacks

Vibe-coded repos rarely have a Dockerfile. Buildpacks detect Node, Python,
Go, and static sites from the repo contents and produce a reproducible image
with a non-root user, without the user writing anything. When a Dockerfile
*is* present it is used verbatim; the buildpack path is the default, not a
restriction. Railpack and Nixpacks were rejected because both are Railway
projects.

Two builders are used:

- **Dynamic apps** (`BUILDER=buildpacks`): `heroku/builder:24`. It installs
  `node_modules` in place (Next.js's Turbopack rejects Paketo's symlinked
  layer), installs devDependencies for the build then prunes them, runs the
  package.json `build` script automatically, and starts from a `Procfile` or
  `npm start`. Python, Go, Ruby, PHP and Java are covered by the same builder.
- **Static sites** (`BUILDER=static`): Paketo, for its `web-servers`
  buildpack that runs the build and serves the output with nginx.

For dynamic Node apps the build step is always the `build` script; a custom
build command is only honored for static sites (via `BP_NODE_RUN_SCRIPTS`).

## Static sites and serverless apps (docs/adr/0001)

An app whose runtime is `static` or `serverless` never becomes an image.
`RUNTIME=static` runs the framework's build and uploads the output folder to
the sites bucket under `{slug}/{sha}/site/` (never `.git`, `.platform`,
`node_modules` or `.env*`, whatever the output folder is); `pages` mode
copies `about.html` to `about/index.html` so the edge finds it.
`RUNTIME=serverless` runs the adapter (OpenNext for Next.js, Nitro's
`aws-lambda` preset for Nuxt), uploads the assets under `assets/`, zips each
function with the platform wrapper (`serverless/platform.mjs`,
`platform-init.mjs`) and the RDS bundle under `functions/`, and always adds
the platform's warmer (`serverless/platform-warmer.mjs`) so a tier change
can reuse the build. The wrapper's tests run with
`node --test builder/serverless/platform.test.mjs`.

Both paths are built to cost the framework's own build time and little
else: `node_modules` come back from the build cache bucket as one archive
keyed by the lockfile's hash (`{slug}/deps-{hash}.tar`, plus
`framework.tar` for `.next/cache`), the source vulnerability and secret
scan runs in the background while the framework builds, and only the
output is scanned afterwards. CodeBuild's phase timings land on the
deployment row, which is how "build plus seconds" is verified.

An app on the `container` runtime whose builder is `static` (a static site
that must run as a container) still uses the Paketo `web-servers` buildpack:
it runs `npm run build` and serves the output directory with nginx, with
push-state fallback so client-side routing works. The control plane sets:

```
BP_NODE_RUN_SCRIPTS=build
BP_WEB_SERVER=nginx
BP_WEB_SERVER_ROOT=dist        # or build/, out/, .
BP_WEB_SERVER_ENABLE_PUSH_STATE=true
```

## Start commands

For buildpack builds the control plane writes the user's start command to a
`Procfile` (`web: <command>`) unless the repo already ships one. Every app
must listen on `$PORT`, which is always `8080` inside the container.

## Security scan

The gate scans the built image once to JSON, echoes one `SCAN_FINDING` line
per finding and one `SCAN_VERDICT` line with the totals, and exits non-zero
only for a class the workspace set to `block` that actually found something.
`SCAN_VULNERABILITIES` and `SCAN_SECRETS` (`warn` | `block`, defaulting to
`warn` and `block`) are the only inputs to that decision: a finding either
blocks or warns, and there is no platform-wide allow list to exempt one.

## Local dry run

```bash
cd builder && ./local-build.sh /path/to/repo static   # or buildpacks / dockerfile
```

`local-build.sh` mirrors the build phase without ECR or Trivy so a build plan
can be checked before it hits CodeBuild.

## Build variables and isolation

App variables are available during dependency installation and builds for static,
serverless and buildpack apps. Each build receives its own staged SSM parameters;
values are not passed as plaintext CodeBuild overrides. `VITE_*`, `NEXT_PUBLIC_*`
and other public frontend variables become part of the generated client assets.
Changing a variable creates a new build identity, even on the same commit.

Dockerfile builds receive every variable as a BuildKit secret and public
`VITE_*`, `NEXT_PUBLIC_*` and `PUBLIC_*` variables as build arguments. Declare
`ARG NEXT_PUBLIC_API_URL` in the build stage to use a public argument. For a
private variable, use `RUN --mount=type=secret,id=MY_KEY ...` and read
`/run/secrets/MY_KEY`; avoid copying secrets into image layers.

The CodeBuild project requires a per-build service-role override. Customer code
can access that app's artifacts, caches and image repository, its own staged
source token and variables, and read-only platform wrappers/mirrors. It cannot
access another app's cache or build credentials. Caches now use the app's `v2`
prefix, and legacy shared caches are not restored. See
[the coordinated rollout notes](../docs/REMEDIATION.md) before upgrading a running
platform.
