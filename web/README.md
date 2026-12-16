# Airstrip web

The UI for Airstrip: connect a GitHub repo, get a URL. React + Vite + TypeScript,
hand-written CSS, a few runtime dependencies beyond React (`react-router-dom`,
OpenFeature, and OpenTelemetry, which loads only when telemetry is on) plus
two bundled font packages. No external fonts or scripts at runtime, so the page
never talks to anything but its own origin, with one exception: the screens
that take a card (the welcome flow's Payment step and Billing's "Add a card")
load Stripe.js from `https://js.stripe.com/v3/` on demand (`src/lib/stripe.ts`),
because Stripe requires it to come from there; the card number goes browser
to Stripe and only a payment method id reaches the control plane. The mock's
`pk_mock…` publishable key makes the form show a stand-in card instead. The product name is not in the
code: `GET /api/v1/meta` returns `productName` ("Airstrip") and `platform`
("airstrip"), and `useProduct()` in `src/lib/product.ts` hands them to the
wordmark, the tab title, every sentence that names the product, and the
`{platform}.json` config file name; "Airstrip" appears literally only as the
fallback before meta answers and in `index.html` / `public/favicon.svg`.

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
will show "Airstrip is not reachable". Storybook and `dev:mock` need nothing
running: the mock (`mock/api.ts`) is seeded from `src/fixtures.ts` plus the
demo scene in `mock/demo.ts` (sixteen apps across both workspaces, one per
state the UI can show: live, building, rollout failed, kept off by the scan,
paused, throttled, suspended database, moved to a container, serverless offer,
job apps, custom domains in every state; `make demo` from the repo root is the
same thing), walks new deployments through queued → building → deploying →
live on a timer, starts one such deployment on `api` when it boots, and
fails any deployment whose commit message contains "fail". It is a Vite
server middleware, so none of it ships in the build. The mock signs you in
as the owner of the `acme` workspace (and an operator), with `side-projects`
as a second workspace you are only a member of; `POST /api/v1/mock/as/member`
makes you a plain member of `acme` who is not an operator, `/as/admin` turns
you back, and `/api/v1/mock/reset` reseeds everything. Billing is Stripe-less
until `POST /api/v1/mock/billing {"configured": true}` (add `"status":
"no_card" | "capped" | "ok"` to shape the current workspace);
`POST /api/v1/mock/github/none` (or `/installed`) pretends the GitHub App is
not (or is) installed, which is what sends you to `/welcome`. An invite link
that answers 410 is `/invite/inv_expired`.

`POST /api/v1/mock/state/{key}` sets up one scene at a time: `db-ok`,
`db-cooldown`, `db-suspended` and `db-full` shape the second app's database,
`resume-used` spends its one resume for the day (so "Resume now" answers 429),
`claimable` and `no-claimable` control the GitHub installations waiting to be
claimed, and `sole-owner` / `shared-owner` decide whether closing the account
is refused. `acme` has apps out of the box, so deleting the workspace and
closing the account both answer 409 until they go.

## Feature flags

The UI reads feature flags through [OpenFeature](https://openfeature.dev)
(`@openfeature/web-sdk` + `@openfeature/react-sdk`, `src/lib/features.ts`).
The control plane decides: `GET /api/v1/meta` returns `features` (a
`{key: boolean}` map that is the same for everyone) and `GET /api/v1/me`
returns `features` decided for that person and workspace, which win over
meta's. The session feeds both into the SDK's in-memory provider with an
evaluation context of `{targetingKey: user id, workspaceId}`, and re-feeds
it whenever `/me` is loaded again. Screens ask `useFlag('key')`; a missing
key reads as off. Every flag only decides what is drawn, the code behind it
stays, and the keys live in `src/lib/flagKeys.ts`:

| Key | Off hides |
|---|---|
| `app-sign-in-gating` | The "Require sign-in" switch in the wizard and its Confirm chip, the Sign-in section in app Settings (and its side-index entry), the "Sign-in" chips on cards and Overview, and the "or sign-in" wording. |
| `custom-domains` | The Domains section in app Settings. |
| `reliable-tier` | The Standard / Reliable tier control in the wizard and in Settings → Size (everything is Standard). |
| `workspace-invites` | The Invite button, the pending-invites card and the invite drawer. |
| `scheduled-jobs` | The Jobs tab and the "Scheduled job" kind in the wizard. |

Not a flag: the **scan policy** is a workspace setting, under Workspace
settings → Security. `scanVulnerabilities` and `scanSecrets` are each `warn`
(the findings are reported on the deployment and it still goes live) or
`block` (the deployment does not go live); the defaults are warn for
vulnerabilities and block for secrets, and owners and admins change them with
`PATCH /api/v1/workspace`. A blocked deployment carries `scanBlocked`, and an
owner or admin can deploy it anyway from the app's Deployments tab
(`POST /api/v1/apps/{name}/deployments/{n}/override`). The mock has
`POST /api/v1/mock/scan/{blocked|warned}` to set both settings at once.

The mock serves the defaults from `src/lib/flagKeys.ts` (everything on
except `app-sign-in-gating`); `POST /api/v1/mock/flags {"app-sign-in-gating":
true}` flips any of them (GET reads them back; `/api/v1/mock/reset` restores
the defaults). Storybook seeds the same defaults and has a "Sign-in gating"
toolbar switch for the stories that show it.

## Observability

The UI traces itself with OpenTelemetry (`src/lib/telemetry.ts`), and only
when the control plane asks: `GET /api/v1/meta` returns `telemetry: true`,
and the session then loads the SDK (`src/lib/telemetry.otel.ts`, its own
chunk, so the base bundle does not carry it). Spans go nowhere but the
page's own origin: a batch exporter posts OTLP/JSON to `POST /otel/v1/traces`
on the control plane, with the session cookie, and the control plane forwards
them to the collector (or answers 204 and drops them when telemetry is off
on its side). The service name is `{platform}-web` (`airstrip-web`), and every
span carries `enduser.id` and `workspace.id` for the signed-in person, updated
when the workspace changes.

What is traced:

- Every same-origin `/api/` fetch (method, URL, status, timing), with a W3C
  `traceparent` header so the control plane's spans join the same trace.
  Stripe, presigned S3 URLs and the exporter's own POST are left alone.
- Page load (document-load instrumentation: navigation, resources, first
  paint).
- One span per navigation, named after the matched route pattern
  (`route /apps/:name/deployments`), with the concrete path as `url.path`.
- UI actions wrapped in `withSpan(name, attributes, fn)`: `deploy now`,
  `create app`, `invite`, `rollback` and the operator's `database cooldown`
  / `suspend` / `resume`. The API calls inside become child spans.
- Errors. A screen crash (`RouteError` / `ErrorScreen`) is recorded as an
  exception event on an `error` span, and the screen shows "Reference:
  {trace id}" under the message. An `ApiError` keeps the `X-Trace-Id` the
  control plane answered with, and `failure(e, fallback)` from
  `src/api/client.ts` hands toasts the same reference line, so a person can
  quote it to support and the team can open the exact trace.

To see spans: point the control plane's collector at SigNoz or Jaeger, open
Traces there, and filter by service `airstrip-web`. A UI trace reads as the
route or action span on top, the `/api/` fetch under it, and the control
plane's handler spans under that. Paste a "Reference" id into the trace
search to land on the request a person reported. In `npm run dev:mock` the
mock answers `telemetry: true` and logs how many spans each batch carried
(`otel: 12 spans received`) instead of keeping them.

## Sign-in and roles

Sign-in is GitHub: `/auth/login` sends the browser to GitHub and back, and
`GET /api/v1/me` returns the person with the workspace they are in. Two kinds
of rights, never mixed up in the UI:

- `me.workspace.role` (`owner` / `admin` / `member`) is workspace-level. Owners
  and admins manage GitHub installations, deploy notifications, members and invites, can make an app public, and see the
  workspace's activity; only owners change billing, grant `owner`, remove
  people, or delete the workspace. Checks read `me.workspace.role !== 'member'`.
- `me.operator` is platform-level: the Airstrip team. Operators see the Egress
  tab and the database server, toggle other operators, and see activity across
  every workspace.

App names are unique within a workspace and are what routes use
(`/apps/:name`); the infrastructure name (`app.slug`, like `api-7f3k`) is what
the address is built from and what operator actions are keyed by.

## Design

Decided in the design wizard on 2026-09-02, recorded in `src/styles/tokens.css`:
Inter + JetBrains Mono, an ultramarine accent, "Fog" neutrals (cool gray
field, white cards, soft shadow), 8px radius with an accent primary button,
light and dark. The product mark (the name's first letter on an accent tile,
`src/ui/Identity`; `public/favicon.svg` is the same "A" drawn by hand) sits in
the corner and nowhere else. Reference product
for density and layout: Vercel.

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
                (Domains, Tier included), database/ (SQL console, limits chip,
                state banner), workspace/ (the workspace settings cards),
                operator/ (the console's tables and cards), admin/ (the
                database server card), billing/ (cap slider, Stripe card form,
                capped notice), onboarding/ (the welcome flow's steps)
  pages/        one file per screen; app/ holds the tab panels
  fixtures.ts   sample data for stories
  index.css     fonts + tokens + base
.storybook/     Storybook config; stories render inside a MemoryRouter with a
                light / dark / system toolbar switch
```

## Routes

| Path | Screen |
|---|---|
| `/` | Apps board: one card per app in your workspace ("{n} apps in {workspace}"). Polls while any deployment is in flight. Shows an amber notice when the workspace is at its spending cap. Sends you to `/welcome` while the workspace has no GitHub installation or (when the platform bills) no card, and once when the board is empty. |
| `/welcome` | The first run: Sign in ✓ → Connect GitHub (install the App, "I've installed it") → Payment (Stripe card form and the cap slider; "Not needed here" on a Stripe-less platform) → First app. Each step is done when the workspace says so. Dismissal is remembered per workspace in localStorage, only once everything is met. |
| `/new` | Three-step wizard: pick a repository, configure (detection fills the form), confirm the read-back (with the Standard / Reliable tier), create. Redirects to `/welcome` while GitHub or payment is unmet; with no card on file, Create becomes "Add a payment method first". A 402 says why (no card, or the cap). |
| `/invite/:token` | Works signed out: who invited whom into which workspace; "Continue with GitHub" comes back here, "Join" accepts and switches into the workspace. Says so when the signed-in email does not match, and when the link expired. |
| `/apps/:name` | App header (name, address, status, labeled stepper while deploying) with tabs. A web app set to 0 instances reads "Paused" (two-bar mark, gray) here and on its board card, with a link to Settings → Size. |
| `/apps/:name` | Overview: latest deployment, address and source, what is attached, recent activity. |
| `/apps/:name/deployments` | Deployment timeline with build logs and rollback. Findings show in plain words with the fix; a live deployment that carries some gets a "Findings" chip, and a blocked one can be deployed anyway by a workspace owner or admin. |
| `/apps/:name/logs` | Runtime logs with follow mode. |
| `/apps/:name/metrics` | CPU, memory and requests with 5xx, per-bucket bars with deployment markers, 1h to 7d. Overview shows last-hour tiles. |
| `/apps/:name/database` | Only with Postgres attached. A limits chip in the tab bar ("Postgres · 10 connections · 2 GB", or the state) opens "Your database"; a banner sits on top while the database is cooling down, suspended, or full and read-only (also shown on Overview, and as "Throttled" / "Suspended" in the header and on the board card). Then Tables and Schema sub-tabs, a typed row grid, and a SQL console drawer (read only, or audited read-and-write). |
| `/apps/:name/storage` | Only with storage attached. S3 browser: folders, drag-drop uploads with progress, downloads, bulk delete, details panel. |
| `/apps/:name/settings` | Sectioned settings with a side index: general, domains (custom domains with the two DNS records to add and a status per domain), build, sign-in, size (with the tier), variables, add-ons, delete. Each section saves on its own. |
| `/apps/:name/variables`, `/database` | Redirect into Settings (old tab URLs). |
| `/apps/:name/egress` | What the app's tasks talked to. Operators only. |
| `/workspace` | Workspace settings with a side index: General (name; slug read only), Members (roles, remove, leave; Invite drawer with a one-time link), Pending invites, GitHub (installations; "Install on GitHub ↗"; detach), Notifications (Slack), Billing (card on file, cap slider, this month so far), Activity, Delete. Members see General, Members and Billing read-only. `/admin` redirects here. |
| `/operator` | The operator console (operators only; others get Not found), with tabs: Workspaces (with an "Exempt from billing" switch), People (the operator switch), Database, Activity across every workspace. The top bar shows an amber "Operator" chip here; the console is reached from the account menu. |
| anything else | Not found. |

The workspace switcher in the top bar lists every workspace you belong to,
creates one inline (`POST /workspaces`, which switches into it), and links to
`/workspace`. The account menu on the right holds "Operator console" (for
operators) and "Sign out".

The API contract lives in `docs/API.md` at the repo root. If it changes,
update `src/api/types.ts` to match.
