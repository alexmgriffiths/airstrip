# Runway web

The UI for Runway: connect a GitHub repo, get a URL. React + Vite + TypeScript,
hand-written CSS, one runtime dependency beyond React (`react-router-dom`) plus
two bundled font packages. No external fonts or scripts at runtime, so the page
never talks to anything but its own origin.

## Run it

```bash
npm install
npm run dev              # http://localhost:5173, proxies /api /auth /webhooks /setup to :8080
npm run dev:mock         # same, but an in-memory mock API answers; nothing else needs to run
npm run storybook        # http://localhost:6006, every component in isolation
npm run build            # -> dist/, served by the Go control plane in production
npm run build-storybook  # -> storybook-static/, not shipped
npm run lint
```

Start the control plane first (`make api` from the repo root) or every screen
will show "Runway is not reachable". Storybook and `dev:mock` need nothing
running: the mock (`mock/api.ts`) is seeded from `src/fixtures.ts`, walks new
deployments through queued → building → deploying → live on a timer, and
fails any deployment whose commit message contains "fail". It is a Vite
server middleware, so none of it ships in the build.

## Design

Decided in the design wizard on 2026-09-02, recorded in `src/styles/tokens.css`:
Inter + JetBrains Mono, an ultramarine accent, "Fog" neutrals (cool gray
field, white cards, soft shadow), 8px radius with an accent primary button,
light and dark. Brand-adjacent rather than branded: the Fufild mark sits in
the corner and nowhere else. Reference product for density and layout: Vercel.

Status colors (green / amber / red / blue) are separate from the accent and
never change with it.

## Components first

Everything visual is a component under `src/ui` with its CSS and a story
next to it. Pages compose components and own data fetching; the pieces that
need data are written so a story can hand them fixtures (`src/fixtures.ts`,
shaped exactly like `docs/API.md`). If a change is visual, make it in the
component and check it in Storybook before touching a page.

```
src/
  api/          typed fetch client + types mirrored from docs/API.md
  styles/       tokens.css (every color, radius, font) and base.css (reset, utilities)
  ui/           one folder per component: Thing.tsx, Thing.css, Thing.stories.tsx
  components/   feature pieces built from ui/: Session, Shell, AppHeader,
                DeploymentTimeline, AuditList, BuildLog, settings/ sections
  pages/        one file per screen; app/ holds the tab panels
  fixtures.ts   sample data for stories
  index.css     fonts + tokens + base
.storybook/     Storybook config; stories render inside a MemoryRouter with a
                light / dark / system toolbar switch
```

## Routes

| Path | Screen |
|---|---|
| `/` | Apps board: one card per app. Polls while any deployment is in flight. |
| `/new` | Three-step wizard: pick a repository, configure (detection fills the form), confirm the read-back, create. |
| `/apps/:name` | App header (name, address, status, labeled stepper while deploying) with tabs. A web app set to 0 instances reads "Paused" (two-bar mark, gray) here and on its board card, with a link to Settings → Size. |
| `/apps/:name` | Overview: latest deployment, address and source, what is attached, recent activity. |
| `/apps/:name/deployments` | Deployment timeline with build logs and rollback. A build the security scan blocked shows each finding in plain words with the fix; admins can allow a vulnerability id from there and rebuild. |
| `/apps/:name/logs` | Runtime logs with follow mode. |
| `/apps/:name/metrics` | CPU, memory and requests with 5xx, per-bucket bars with deployment markers, 1h to 7d. Overview shows last-hour tiles. |
| `/apps/:name/database` | Only with Postgres attached. Tables and Schema sub-tabs, a typed row grid, and a SQL console drawer (read only, or audited read-and-write). |
| `/apps/:name/storage` | Only with storage attached. S3 browser: folders, drag-drop uploads with progress, downloads, bulk delete, details panel. |
| `/apps/:name/settings` | Sectioned settings with a side index: general, build, sign-in, size, variables, add-ons, delete. Each section saves on its own. |
| `/apps/:name/variables`, `/database` | Redirect into Settings (old tab URLs). |
| `/admin` | Deployable repositories (with pending requests), allowed vulnerabilities, deploy notifications, people and roles, global activity. Admins only. |
| anything else | Not found. |

The API contract lives in `docs/API.md` at the repo root. If it changes,
update `src/api/types.ts` to match.
