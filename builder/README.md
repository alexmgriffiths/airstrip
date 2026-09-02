# builder

Everything that turns a commit into a scanned image in ECR. Runs inside one
CodeBuild project (`runway-sandbox-build`) with a privileged Docker
environment. The control plane starts builds and polls their status; nothing
here has a persistent identity beyond the CodeBuild service role.

## Flow

```
control plane ──StartBuild(env overrides)──▶ CodeBuild
                                              │  clone commit (installation token)
                                              │  BUILDER=dockerfile → docker build
                                              │  BUILDER=buildpacks → pack build (Paketo)
                                              │  BUILDER=static     → pack build with nginx web server
                                              │  trivy image (HIGH/CRITICAL = fail)
                                              │  docker push → ECR runway/{app}:{sha}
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

## Static sites

Vite, Create React App, Astro (static) and plain `index.html` repos use the
Paketo `web-servers` buildpack: it runs `npm run build` and serves the output
directory with nginx, with push-state fallback so client-side routing works.
The control plane sets:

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

## Local dry run

```bash
cd builder && ./local-build.sh /path/to/repo static   # or buildpacks / dockerfile
```

`local-build.sh` mirrors the build phase without ECR or Trivy so a build plan
can be checked before it hits CodeBuild.
