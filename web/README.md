# Runway web

The UI for Runway: connect a GitHub repo, get a URL. React + Vite + TypeScript,
hand-written CSS, one dependency beyond React (`react-router-dom`). No
external fonts or scripts, so the page never talks to anything but its own
origin.

## Run it

```bash
npm install
npm run dev        # http://localhost:5173, proxies /api /auth /webhooks /setup to :8080
npm run build      # -> dist/, served by the Go control plane in production
npm run lint
```

Start the control plane first (`make api` from the repo root) or every screen
will show "Runway is not reachable".

## Routes

| Path | Screen |
|---|---|
| `/` | Apps board. Polls while any deployment is in flight. |
| `/new` | Two-step wizard: pick a repository, review the detected build plan, create. |
| `/apps/:name` | App header (URL, status, runway strip) with tabs below. |
| `/apps/:name` | Deployments timeline, deploy now, rollback, build logs. |
| `/apps/:name/logs` | Runtime logs with auto-refresh. |
| `/apps/:name/variables` | Environment variables (names only; values are write-only). |
| `/apps/:name/database` | One-click Postgres. |
| `/apps/:name/settings` | Build/run settings and the delete flow. |
| `/admin` | People and roles, global activity feed. Admins only. |
| anything else | Not found. |

## Layout

```
src/
  api/        typed fetch client + types mirrored from docs/API.md
  components/ Session (auth gate), Shell, StatusBadge, RunwayStrip, Field, Toast, ...
  lib/        relative time, slug rules, usePoll
  pages/      one file per screen; app/ holds the tab panels
  index.css   design tokens and every style
```

The API contract lives in `docs/API.md` at the repo root. If it changes,
update `src/api/types.ts` to match.
