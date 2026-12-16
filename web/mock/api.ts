// A dev-only, in-memory stand-in for the Go control plane so the UI can be
// driven end to end without AWS, Postgres or GitHub. Enabled with
// `npm run dev:mock`. Never part of the production bundle: this is a Vite
// server middleware, and the data comes from src/fixtures.ts.
//
// It follows docs/API.md closely enough for every screen: sign in / out,
// repos and plan detection, app create / update / delete, deployments that
// advance queued → building → deploying → live on a timer, rollback, build
// and runtime logs, env vars, add-ons, audit, the workspace endpoints
// (members, invites, notifications) and the operator ones.
//
// Two seeded workspaces: acme (the mock user owns it, and it has apps, so
// deleting it and closing the account are both refused) and side-projects (a
// plain member there). The board is the demo scene in mock/demo.ts: one app
// per state the UI can show. POST /api/v1/mock/as/member turns the user into a
// member of acme who is not an operator; /as/admin turns them back, and
// POST /api/v1/mock/state/{key} sets up one scene at a time (a suspended
// database, a claimable installation, a used-up resume).

import type { IncomingMessage, ServerResponse } from 'node:http'
import type { Plugin } from 'vite'
import type { App, AuditEvent, Billing, ClaimableInstallation, CronJob, CronRun, DatabaseInfo, Deployment, Domain, EnvVar, GitHubInstallation, Invite, LogLine, OperatorDatabase, OperatorUser, PaymentMethod, Repo, User, Workspace, WorkspaceMember, WorkspaceRole } from '../src/api/types.ts'
import * as fx from '../src/fixtures.ts'
import { defaultFeatures } from '../src/lib/flagKeys.ts'
import * as demo from './demo.ts'

type State = {
  signedIn: boolean
  me: User
  users: OperatorUser[]
  /** Every workspace, with the mock user's role in each (as GET /workspaces returns them). */
  workspaces: Workspace[]
  members: Record<string, WorkspaceMember[]>
  invites: Record<string, Invite[]>
  /** Invite token -> { workspace id, invite id }. */
  tokens: Record<string, { workspaceId: string; inviteId: string }>
  repos: Repo[]
  apps: App[]
  deployments: Record<string, Deployment[]>
  env: Record<string, EnvVar[]>
  audit: AuditEvent[]
  /** Audit event id -> workspace it happened in (events have no workspace field of their own). */
  auditWorkspace: Record<number, string>
  runtimeLogs: Record<string, LogLine[]>
  buildStarted: Record<string, number>
  objects: Record<string, MockObject[]>
  jobs: Record<string, CronJob[]>
  runs: Record<string, CronRun[]>
  /** Workspace id -> GitHub App installations that reach it. */
  installations: Record<string, GitHubInstallation[]>
  /** Installations nobody has claimed: made on GitHub without starting from here. */
  claimable: ClaimableInstallation[]
  /** App slug -> when "Resume now" was last used on it; the route allows one a day. */
  resumes: Record<string, string>
  /** App slug -> custom domains. */
  domains: Record<string, Domain[]>
  /** Workspace id -> card, cap, spend, exemption. `configured` is platform-wide (see mockBilling). */
  billing: Record<string, { paymentMethod: PaymentMethod | null; capUSD: number; monthToDateUSD: number; exempt: boolean; allowOverages?: boolean }>
}

type MockObject = { key: string; size: number; lastModified: string; etag: string; contentType: string; body?: Buffer }

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T
const now = () => new Date().toISOString()

function seed(): State {
  const apps = clone(fx.apps)
  // The job app is live and has a schedule row backing its header.
  apps[2].latestDeployment = clone(fx.salesSync.latestDeployment)
  // Seed echo as live (not mid-build) so the first thing you see is calm.
  apps[0].latestDeployment = clone(fx.liveDeployment)
  // hello's database is suspended, so "Resume now" has something to lift.
  apps[1].hasDatabase = true
  apps[1].database = clone(fx.databaseSuspended)
  // Give echo every add-on so the Database and Storage tabs are there to preview.
  apps[0].hasStorage = true
  apps[0].storageRetentionDays = 90
  apps[0].storageBucket = fx.storageBucket
  apps[0].hasCache = true
  // The rest of the board comes from mock/demo.ts: one app per state the UI
  // can show, in both workspaces. Each starts on its newest deployment.
  const demoApps = clone(demo.apps)
  for (const a of demoApps) a.latestDeployment = clone(demo.deployments[a.slug]?.[0] ?? null)
  apps.push(...demoApps)
  // Per-app records are keyed by slug: names repeat across workspaces, slugs never do.
  const audit = [...clone(fx.audit), ...clone(demo.audit).map(({ workspaceId: _w, ...e }) => e)].sort((x, y) => y.at.localeCompare(x.at))
  const auditWorkspace = Object.fromEntries([...fx.audit.map((e) => [e.id, 'w1'] as const), ...demo.audit.map((e) => [e.id, e.workspaceId] as const)])
  const objects = (prefix: string) => fx.storageObjects.map((o) => ({ ...o, key: o.key.replace(/^[^/]+\//, `${prefix}/`), contentType: o.contentType ?? 'application/octet-stream' }))
  return {
    signedIn: true,
    me: clone(fx.admin),
    users: clone(fx.operatorUsers),
    workspaces: clone(fx.workspaces),
    members: {
      w1: clone(fx.members),
      w2: [
        { userId: 'u4', login: 'jlee', email: 'jordan@example.com', name: 'Jordan Lee', avatarUrl: 'https://avatars.example.com/jlee.png', role: 'owner', joinedAt: fx.sideProjects.createdAt },
        { ...clone(fx.members[0]), role: 'member', joinedAt: fx.sideProjects.createdAt },
      ],
    },
    invites: { w1: clone(fx.invites), w2: [] },
    tokens: { inv_7f3k2c9d: { workspaceId: 'w1', inviteId: 'i1' } },
    repos: [...clone(fx.repos), ...clone(demo.repos)],
    apps,
    deployments: {
      [fx.echo.slug]: clone(fx.deployments.filter((d: Deployment) => d.number !== 15)),
      [fx.hello.slug]: [clone(fx.hello.latestDeployment!)],
      [fx.salesSync.slug]: [clone(fx.salesSync.latestDeployment!)],
      ...clone(demo.deployments),
    },
    env: { [fx.echo.slug]: clone(fx.envVars), [fx.hello.slug]: [], [fx.salesSync.slug]: [{ key: 'DATABASE_URL', updatedBy: fx.meta.platform, updatedAt: now() }], ...clone(demo.envVars) },
    audit,
    auditWorkspace,
    runtimeLogs: { [fx.echo.slug]: clone(fx.runtimeLogs), [fx.hello.slug]: [], [fx.salesSync.slug]: [], ...clone(demo.runtimeLogs) },
    buildStarted: {},
    objects: { [fx.echo.slug]: objects('uploads'), [demo.worker.slug]: objects('results'), [demo.invoices.slug]: objects('exports') },
    jobs: { [fx.echo.slug]: clone(fx.jobs), [fx.salesSync.slug]: [clone(fx.salesSync.job!)], ...clone(demo.jobs) },
    runs: { [fx.echo.slug]: clone(fx.jobRuns), [fx.salesSync.slug]: clone(fx.salesSyncRuns), ...clone(demo.runs) },
    installations: { w1: clone(fx.githubStatus.installations), w2: clone(demo.sideProjectsInstallations) },
    claimable: clone(fx.githubClaimable.claimable),
    resumes: {},
    domains: { [fx.echo.slug]: clone(fx.domains), ...clone(demo.domains) },
    billing: {
      w1: { paymentMethod: clone(fx.billing.paymentMethod), capUSD: fx.billing.capUSD, monthToDateUSD: fx.billing.usageUSD ?? 0, exempt: false },
      w2: { paymentMethod: null, capUSD: 25, monthToDateUSD: 0, exempt: true },
    },
  }
}

/**
 * One app is mid-deploy when the page opens: a push to acme/api just landed,
 * and the mock walks it queued → building → deploying → live on its timer.
 */
function seedInProgress() {
  const a = state.apps.find((x) => x.name === demo.inProgress.app && x.workspaceId === 'w1')
  if (a) startDeployment(a, { trigger: 'push', by: 'github', sha: demo.inProgress.sha, message: demo.inProgress.message })
}

let state = seed()
/** Feature flags the mock serves on /meta and /me; `POST /api/v1/mock/flags {key: bool}` flips them. */
let mockFlags: Record<string, boolean> = { ...defaultFeatures }
let nextAudit = 100
let mockSlack = true
/** Stripe-less by default; `POST /api/v1/mock/billing {configured: true}` turns billing on. */
let mockBilling = false
/** Spans the UI has posted to /otel/v1/traces since the server started; each batch is logged once. */
let mockSpans = 0
let logInfo: (msg: string) => void = (msg) => console.info(msg)
seedInProgress()

function billingFor(wsId: string): Billing {
  const b = (state.billing[wsId] ??= { paymentMethod: null, capUSD: 25, monthToDateUSD: 0, exempt: false })
  if (!mockBilling) return { configured: false, status: 'exempt', paymentMethod: null, capUSD: 0, minimumUSD: 0, monthToDateUSD: 0, publishableKey: '' }
  const status: Billing['status'] = b.exempt ? 'exempt' : !b.paymentMethod ? 'no_card' : b.monthToDateUSD >= (b.allowOverages ? b.capUSD : 20) ? 'capped' : 'ok'
  return { configured: true, status, paymentMethod: b.paymentMethod, capUSD: b.capUSD, minimumUSD: 20, allowOverages: b.allowOverages ?? false, usageUSD: b.monthToDateUSD, monthToDateUSD: Math.max(20, Math.round(b.monthToDateUSD * 100) / 100), publishableKey: 'pk_mock_airstrip' }
}

/** A 402 when the workspace cannot pay for a new deployment. */
function billingBlock(res: ServerResponse): boolean {
  const b = billingFor(state.me.workspace.id)
  if (!b.configured || b.status === 'ok' || b.status === 'exempt') return false
  send(res, 402, { error: b.status === 'no_card' ? 'add a payment method first' : 'this workspace reached its monthly cap', reason: b.status })
  return true
}

function log(actor: string, action: string, appName: string | null, detail: Record<string, unknown> = {}, workspaceId = state.me.workspace.id) {
  const id = nextAudit++
  state.audit.unshift({ id, at: now(), actorEmail: actor, action, appName, detail })
  state.auditWorkspace[id] = workspaceId
}

/** Apps in the workspace the mock user is looking at; names are unique only within it. */
function workspaceApps(): App[] {
  return state.apps.filter((a) => a.workspaceId === state.me.workspace.id)
}

function app(name: string): App | undefined {
  return workspaceApps().find((a) => a.name === name)
}

const wsAdmin = () => state.me.workspace.role !== 'member'

/** A repository is deployable when it comes through an installation this workspace has. */
function reachable(r: Repo): boolean {
  return (state.installations[state.me.workspace.id] ?? []).some((i) => i.id === r.installationId)
}

const notInstalled = 'This repository is not in a GitHub App installation for this workspace. Choose it on GitHub, then try again.'

/** Infrastructure name: the display name plus four random characters, like the control plane. */
function slugFor(name: string): string {
  const tail = Array.from({ length: 4 }, () => 'abcdefghjkmnpqrstuvwxyz23456789'[Math.floor(Math.random() * 31)]).join('')
  return `${name.slice(0, 35)}-${tail}`
}

function token(): string {
  return 'inv_' + Array.from({ length: 12 }, () => 'abcdefghijklmnopqrstuvwxyz0123456789'[Math.floor(Math.random() * 36)]).join('')
}

/** A freshly provisioned database: the standard limits, empty, fine. */
function freshDatabase(): DatabaseInfo {
  return { ...clone(fx.database), sizeBytes: 8 * 1024 * 1024, measuredAt: now() }
}

/** The operator view of the one server, derived from whichever apps (in any workspace) have a database. */
function operatorDatabase(): OperatorDatabase {
  const withDb = state.apps.filter((a) => a.hasDatabase && a.database)
  const rows = withDb.map((a, i) => {
    const db = a.database!
    const backends = db.state === 'suspended' ? 0 : db.state === 'cooldown' ? db.limits.connections : Math.min(db.limits.connections, 1 + ((i * 3) % 5))
    return {
      slug: a.slug,
      name: a.name,
      ownerEmail: a.ownerEmail,
      backends,
      limit: db.limits.connections,
      activeShare: db.state === 'suspended' ? 0 : Math.round((backends / 12) * 100) / 100,
      sizeBytes: db.sizeBytes,
      state: db.state,
      readOnly: db.readOnly,
      until: db.until,
      incidents24h: db.state === 'ok' ? 0 : db.state === 'notice' ? 1 : db.state === 'cooldown' ? 2 : 5,
    }
  })
  const connections = rows.reduce((n, r) => n + r.backends, 0) + 21
  return {
    enabled: true,
    instance: {
      maxConnections: 112,
      connections,
      cpuPercent: Math.min(100, 12 + Math.round(rows.reduce((n, r) => n + r.activeShare * 60, 0))),
      storageBytes: rows.reduce((n, r) => n + r.sizeBytes, 0) + Math.round(3.2 * 1024 ** 3),
      allocatedBytes: 20 * 1024 ** 3,
      sampledAt: now(),
    },
    apps: rows,
  }
}

/** Kick off a deployment and walk it through the phases on a timer. */
function startDeployment(a: App, opts: { trigger: Deployment['trigger']; by: string; image?: string; sha?: string; message?: string; override?: boolean }) {
  const list = (state.deployments[a.slug] ??= [])
  const number = (list[0]?.number ?? 0) + 1
  const d: Deployment = {
    id: `${a.slug}-d${number}`,
    appId: a.id,
    number,
    commitSha: opts.sha ?? Array.from({ length: 40 }, () => '0123456789abcdef'[Math.floor(Math.random() * 16)]).join(''),
    commitMessage: opts.message ?? `Mock ${opts.trigger} deployment #${number}`,
    trigger: opts.trigger,
    triggeredBy: opts.by,
    artifact: '',
    note: '',
    status: 'queued',
    buildStatus: 'pending',
    rolloutStatus: 'pending',
    imageUri: opts.image ?? '',
    scanPassed: null,
    scanFindings: [],
    scanSummary: '',
    scanBlocked: '',
    stackEvent: '',
    startedAt: now(),
    finishedAt: null,
  }
  list.unshift(d)
  a.latestDeployment = d
  a.status = 'active'
  a.updatedAt = now()
  state.buildStarted[d.id] = Date.now()
  log(opts.by, 'deployment.started', a.name, { number, trigger: opts.trigger }, a.workspaceId)

  // An override deploys a build the scan kept off, so it never fails the scan again.
  const fail = !opts.override && /fail/i.test(d.commitMessage)
  // A cancelled deployment stops advancing.
  const step = (ms: number, fn: () => void) =>
    setTimeout(() => {
      if (d.finishedAt) return
      fn()
    }, ms)
  step(2500, () => {
    d.status = 'building'
    d.buildStatus = 'running'
  })
  step(9000, () => {
    if (fail) {
      // What the scan found on this build.
      d.scanFindings = clone(fx.scanFindings)
      const blocking = d.scanFindings
      const ws = state.workspaces.find((w) => w.id === a.workspaceId) ?? state.me.workspace
      const secrets = blocking.filter((f) => f.kind === 'secret').length
      const vulns = blocking.filter((f) => f.kind === 'vuln').length
      d.scanBlocked = secrets > 0 && ws.scanSecrets === 'block' ? 'secrets' : vulns > 0 && ws.scanVulnerabilities === 'block' ? 'vulnerabilities' : ''
      if (d.scanBlocked) {
        d.status = 'failed'
        d.buildStatus = 'failed'
        d.scanPassed = false
        d.scanSummary =
          d.scanBlocked === 'secrets'
            ? `The security scan kept this build off: ${secrets} secret${secrets === 1 ? '' : 's'} in the app's files, which this workspace blocks. Each finding below says what to do.`
            : `The security scan kept this build off: ${vulns} vulnerabilit${vulns === 1 ? 'y' : 'ies'} with a fix available, which this workspace blocks. Each finding below says what to update.`
        d.stackEvent = d.scanSummary
        d.rolloutStatus = 'skipped'
        d.finishedAt = now()
        log('github', 'deployment.failed', a.name, { number, reason: 'scan', blocked: d.scanBlocked }, a.workspaceId)
        return
      }
      // Warn only: the findings are reported and the deployment carries on.
      d.scanSummary = `The security scan reported ${blocking.length} finding${blocking.length === 1 ? '' : 's'}. This workspace warns rather than blocks, so the deployment went live. Each one below says what to update.`
    }
    d.buildStatus = 'succeeded'
    d.scanPassed = true
    d.imageUri = d.imageUri || `123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/${a.slug}@sha256:${d.commitSha.slice(0, 12)}…`
    d.status = 'deploying'
    d.rolloutStatus = 'running'
    d.stackEvent = 'ECS deployment in progress: 0 of 1 tasks healthy'
  })
  step(16000, () => {
    if (d.buildStatus === 'failed') return
    d.status = 'live'
    d.rolloutStatus = 'succeeded'
    d.stackEvent = ''
    d.finishedAt = now()
    for (const other of list) if (other !== d && other.status === 'live') other.status = 'superseded'
    a.updatedAt = now()
    log('github', 'deployment.live', a.name, { number }, a.workspaceId)
    ;(state.runtimeLogs[a.slug] ??= []).push({ ts: now(), message: ` ✓ Ready in ${400 + Math.floor(Math.random() * 600)}ms` })
  })
  return d
}

function buildLogFor(d: Deployment): LogLine[] {
  const started = state.buildStarted[d.id]
  if (!started) return clone(fx.buildLogs).map((l: LogLine) => ({ ...l, ts: d.startedAt }))
  if (d.status === 'queued') return []
  const elapsed = Date.now() - started
  const n = Math.min(fx.buildLogs.length, Math.max(1, Math.floor((elapsed - 2500) / 800)))
  const lines = fx.buildLogs.slice(0, n).map((l: LogLine, i: number) => ({ ts: new Date(started + 2500 + i * 800).toISOString(), message: l.message }))
  if (d.buildStatus === 'failed') lines.push({ ts: now(), message: 'trivy: HIGH: CVE-2026-1234 in openssl (fixed in 3.4.2) — failing the build' })
  return lines
}

async function body(req: IncomingMessage): Promise<Record<string, unknown>> {
  const chunks: Buffer[] = []
  for await (const c of req) chunks.push(c as Buffer)
  const text = Buffer.concat(chunks).toString('utf8')
  return text ? (JSON.parse(text) as Record<string, unknown>) : {}
}

function send(res: ServerResponse, status: number, data?: unknown) {
  res.statusCode = status
  if (data === undefined) return res.end()
  res.setHeader('Content-Type', 'application/json')
  res.end(JSON.stringify(data))
}
const err = (res: ServerResponse, status: number, message: string) => send(res, status, { error: message })

export function mockApi(): Plugin {
  return {
    name: 'airstrip-mock-api',
    configureServer(server) {
      logInfo = (msg) => server.config.logger.info(msg)
      logInfo('  ➜  mock API: serving /api/v1 from src/fixtures.ts (no Go control plane needed)')
      server.middlewares.use(async (req, res, next) => {
        const url = new URL(req.url ?? '/', 'http://localhost')
        const p = url.pathname
        const m = req.method ?? 'GET'
        if (!p.startsWith('/api/') && !p.startsWith('/auth/') && !p.startsWith('/__mock-s3/') && !p.startsWith('/otel/')) return next()
        try {
          await handle(m, p, url, req, res)
        } catch (e) {
          err(res, 500, e instanceof Error ? e.message : String(e))
        }
      })
    },
  }
}

async function handle(m: string, p: string, url: URL, req: IncomingMessage, res: ServerResponse) {
  // ---- auth
  if (p === '/auth/login') {
    state.signedIn = true
    res.statusCode = 302
    res.setHeader('Location', url.searchParams.get('next') || '/')
    return res.end()
  }
  if (p === '/auth/logout') {
    state.signedIn = false
    return send(res, 204)
  }
  if (p === '/api/v1/meta') return send(res, 200, { ...fx.meta, features: { ...mockFlags }, telemetry: true })

  // ---- telemetry: the UI posts OTLP/JSON batches here; the real control plane forwards them, this counts them
  if (p === '/otel/v1/traces') {
    if (m !== 'POST') return err(res, 405, 'POST only.')
    const batch = await body(req)
    let n = 0
    for (const rs of (batch.resourceSpans as { scopeSpans?: { spans?: unknown[] }[] }[] | undefined) ?? [])
      for (const ss of rs.scopeSpans ?? []) n += ss.spans?.length ?? 0
    mockSpans += n
    logInfo(`  ➜  otel: ${n} span${n === 1 ? '' : 's'} received (${mockSpans} since start)`)
    return send(res, 204)
  }

  // ---- invite links resolve before sign-in, so the page can say what it is for
  let mm = p.match(/^\/api\/v1\/invites\/([^/]+)(\/accept)?$/)
  if (mm) {
    const t = state.tokens[decodeURIComponent(mm[1])]
    const inv = t ? state.invites[t.workspaceId]?.find((i) => i.id === t.inviteId) : undefined
    const ws = t ? state.workspaces.find((w) => w.id === t.workspaceId) : undefined
    if (mm[1] === 'inv_expired') return err(res, 410, 'That invite has expired.')
    if (!t || !inv || !ws) return err(res, 404, 'That invite link is not valid any more.')
    if (!mm[2] && m === 'GET') return send(res, 200, { workspace: { ...ws, role: inv.role }, email: inv.email, role: inv.role, invitedBy: inv.invitedBy, expiresAt: inv.expiresAt })
    if (mm[2] && m === 'POST') {
      if (!state.signedIn) return err(res, 401, 'Sign in first.')
      if (state.me.email.toLowerCase() !== inv.email.toLowerCase()) return err(res, 403, `This invitation is for ${inv.email}.`)
      const list = (state.members[ws.id] ??= [])
      if (!list.some((x) => x.userId === state.me.id)) list.push({ userId: state.me.id, login: state.me.login, email: state.me.email, name: state.me.name, avatarUrl: state.me.avatarUrl, role: inv.role, joinedAt: now() })
      state.invites[ws.id] = state.invites[ws.id].filter((i) => i.id !== inv.id)
      delete state.tokens[mm[1]]
      const joined: Workspace = { ...ws, role: inv.role }
      state.workspaces = [...state.workspaces.filter((w) => w.id !== ws.id), joined]
      log(state.me.email, 'workspace.join', null, { workspace: ws.slug, role: inv.role }, ws.id)
      return send(res, 200, joined)
    }
    return err(res, 405, 'Method not allowed.')
  }

  if (!state.signedIn) return err(res, 401, 'Sign in first.')
  if (p === '/api/v1/me' && m === 'GET') return send(res, 200, { ...state.me, features: { ...mockFlags } })
  if (p === '/api/v1/me' && m === 'DELETE') {
    // Refused while this person is the only owner of a workspace that still has apps.
    const stuck = state.workspaces
      .filter((w) => {
        const list = state.members[w.id] ?? []
        const owners = list.filter((x) => x.role === 'owner')
        const sole = owners.length === 1 && owners[0].userId === state.me.id
        return sole && state.apps.some((a) => a.workspaceId === w.id)
      })
      .map((w) => w.name)
    if (stuck.length) return send(res, 409, { error: `You are the only owner of ${stuck.length === 1 ? 'a workspace that still has' : 'workspaces that still have'} apps. Make someone else an owner, or delete the apps and the workspace.`, workspaces: stuck })
    for (const w of state.workspaces) state.members[w.id] = (state.members[w.id] ?? []).filter((x) => x.userId !== state.me.id)
    log(state.me.email, 'account.close', null, { user: state.me.login })
    state.signedIn = false
    return send(res, 204)
  }

  // ---- workspaces
  if (p === '/api/v1/workspaces' && m === 'GET') return send(res, 200, state.workspaces)
  if (p === '/api/v1/workspaces' && m === 'POST') {
    const b = await body(req)
    const name = String(b.name ?? '').trim()
    if (name.length < 2 || name.length > 60) return err(res, 400, 'Give the workspace a name between 2 and 60 characters.')
    const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || `workspace-${Date.now()}`
    if (state.workspaces.some((w) => w.slug === slug)) return err(res, 409, 'You already have a workspace with that name.')
    const ws: Workspace = { id: `w${Date.now()}`, slug, name, role: 'owner', scanVulnerabilities: 'warn', scanSecrets: 'block', createdAt: now() }
    state.workspaces.push(ws)
    state.members[ws.id] = [{ userId: state.me.id, login: state.me.login, email: state.me.email, name: state.me.name, avatarUrl: state.me.avatarUrl, role: 'owner', joinedAt: now() }]
    state.invites[ws.id] = []
    log(state.me.email, 'workspace.create', null, { workspace: slug }, ws.id)
    return send(res, 201, ws)
  }
  if (p === '/api/v1/me/workspace' && m === 'PUT') {
    const b = await body(req)
    const ws = state.workspaces.find((w) => w.id === String(b.id ?? ''))
    if (!ws) return err(res, 404, 'You are not in that workspace.')
    state.me.workspace = clone(ws)
    return send(res, 200, state.me)
  }
  if (p === '/api/v1/workspace' && m === 'PATCH') {
    if (!wsAdmin()) return err(res, 403, 'Only workspace owners and admins can change workspace settings.')
    const b = await body(req)
    const ws = state.workspaces.find((w) => w.id === state.me.workspace.id)!
    const policy = (v: unknown) => (v === 'warn' || v === 'block' ? v : null)
    let touched = false
    for (const key of ['scanVulnerabilities', 'scanSecrets'] as const) {
      if (!(key in b)) continue
      const value = policy(b[key])
      if (!value) return err(res, 400, `${key} has to be "warn" or "block".`)
      ws[key] = value
      state.me.workspace[key] = value
      log(state.me.email, 'workspace.scan-policy', null, { [key]: value })
      touched = true
    }
    if ('name' in b) {
      const name = String(b.name ?? '').trim()
      if (name.length < 2 || name.length > 60) return err(res, 400, 'Give the workspace a name between 2 and 60 characters.')
      ws.name = name
      state.me.workspace.name = name
      log(state.me.email, 'workspace.rename', null, { name })
      touched = true
    }
    if (!touched) return err(res, 400, 'Nothing to change.')
    return send(res, 200, ws)
  }
  if (p === '/api/v1/workspace/members' && m === 'GET') return send(res, 200, state.members[state.me.workspace.id] ?? [])
  mm = p.match(/^\/api\/v1\/workspace\/members\/([^/]+)$/)
  if (mm) {
    if (!wsAdmin()) return err(res, 403, 'Only workspace owners and admins can change members.')
    const list = state.members[state.me.workspace.id] ?? []
    const mem = list.find((x) => x.userId === decodeURIComponent(mm![1]))
    if (!mem) return err(res, 404, 'Not a member of this workspace.')
    if (m === 'PATCH') {
      const b = await body(req)
      const role = String(b.role ?? '') as WorkspaceRole
      if (!['owner', 'admin', 'member'].includes(role)) return err(res, 400, 'Role must be owner, admin or member.')
      if (mem.role === 'owner' && role !== 'owner' && list.filter((x) => x.role === 'owner').length === 1) return err(res, 409, 'A workspace needs at least one owner.')
      mem.role = role
      if (mem.userId === state.me.id) state.me.workspace.role = role
      log(state.me.email, 'workspace.role', null, { user: mem.login, role })
      return send(res, 200, mem)
    }
    if (m === 'DELETE') {
      // A workspace always keeps an owner: the last one leaving hands it to the
      // longest-standing admin, and cannot leave when there is none.
      if (mem.role === 'owner' && list.filter((x) => x.role === 'owner').length === 1) {
        const heir = list.filter((x) => x.role === 'admin' && x.userId !== mem.userId).sort((a, b) => a.joinedAt.localeCompare(b.joinedAt))[0]
        if (!heir) return err(res, 409, 'A workspace needs at least one owner. Make someone else an owner or an admin first.')
        heir.role = 'owner'
        log(state.me.email, 'workspace.role', null, { user: heir.login, role: 'owner', reason: 'last owner left' })
      }
      state.members[state.me.workspace.id] = list.filter((x) => x !== mem)
      log(state.me.email, 'workspace.remove', null, { user: mem.login })
      return send(res, 204)
    }
  }
  if (p === '/api/v1/workspace/invites' && m === 'GET') return send(res, 200, state.invites[state.me.workspace.id] ?? [])
  if (p === '/api/v1/workspace/invites' && m === 'POST') {
    if (!wsAdmin()) return err(res, 403, 'Only workspace owners and admins can invite people.')
    const b = await body(req)
    const email = String(b.email ?? '').trim().toLowerCase()
    const role = (String(b.role ?? 'member') || 'member') as WorkspaceRole
    if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(email)) return err(res, 400, 'That does not look like an email address.')
    if (!['owner', 'admin', 'member'].includes(role)) return err(res, 400, 'Invite people as owner, admin or member.')
    if (role === 'owner' && state.me.workspace.role !== 'owner') return err(res, 403, 'Only owners can invite owners.')
    const list = (state.invites[state.me.workspace.id] ??= [])
    if (list.some((i) => i.email === email)) return err(res, 409, 'That person already has a pending invite.')
    const tok = token()
    const inv: Invite = { id: `i${Date.now()}`, email, role, invitedBy: state.me.email, createdAt: now(), expiresAt: new Date(Date.now() + 7 * 24 * 60 * 60_000).toISOString(), url: `http://localhost:5173/invite/${tok}` }
    list.unshift(inv)
    state.tokens[tok] = { workspaceId: state.me.workspace.id, inviteId: inv.id }
    log(state.me.email, 'workspace.invite', null, { email, role })
    return send(res, 201, inv)
  }
  mm = p.match(/^\/api\/v1\/workspace\/invites\/([^/]+)$/)
  if (mm && m === 'DELETE') {
    if (!wsAdmin()) return err(res, 403, 'Only workspace owners and admins can revoke invites.')
    const id = decodeURIComponent(mm[1])
    const list = state.invites[state.me.workspace.id] ?? []
    if (!list.some((i) => i.id === id)) return err(res, 404, 'No such invite.')
    state.invites[state.me.workspace.id] = list.filter((i) => i.id !== id)
    for (const [t, v] of Object.entries(state.tokens)) if (v.inviteId === id) delete state.tokens[t]
    log(state.me.email, 'workspace.uninvite', null, { id })
    return send(res, 204)
  }

  // ---- repos: only through installations that reach this workspace
  if (p === '/api/v1/repos') return send(res, 200, state.repos.filter(reachable))
  mm = p.match(/^\/api\/v1\/repos\/(\d+)\/plan$/)
  if (mm) {
    const repo = state.repos.find((r) => r.id === Number(mm![1]))
    if (!repo) return err(res, 404, 'Repository not found.')
    if (!reachable(repo)) return err(res, 403, notInstalled)
    await new Promise((r) => setTimeout(r, 600))
    const isStatic = /hello/.test(repo.name)
    // acme/invoices carries an airstrip.json in the mock, so the wizard's pre-fill can be seen.
    if (Number(mm[1]) === 103) return send(res, 200, { ...fx.plan, startCommand: 'npm start', notes: [...fx.plan.notes, `${fx.meta.platform}.json found; its settings are filled in below.`], config: fx.repoConfig })
    return send(res, 200, isStatic ? { ...fx.plan, framework: 'static', builder: 'static', buildCommand: '', startCommand: '', outputDir: 'public', notes: ['No package.json; serving files as they are.'], config: null } : fx.plan)
  }

  // ---- apps
  if (p === '/api/v1/apps' && m === 'GET') return send(res, 200, workspaceApps())
  if (p === '/api/v1/apps' && m === 'POST') {
    const b = await body(req)
    const name = String(b.name ?? '')
    if (!/^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/.test(name)) return err(res, 400, 'Invalid name.')
    if (app(name)) return err(res, 409, `An app called ${name} already exists in this workspace.`)
    const repo = state.repos.find((r) => r.id === Number(b.repoId))
    if (!repo) return err(res, 404, 'Repository not found.')
    if (!reachable(repo)) return err(res, 403, notInstalled)
    if (b.requireAuth && !fx.meta.authGating) return err(res, 503, 'Sign-in gating is not configured.')
    if (billingBlock(res)) return
    const kind: App['kind'] = b.kind === 'job' ? 'job' : 'web'
    // Sign-in is on unless an admin says otherwise.
    const requireAuth = kind === 'web' && fx.meta.authGating && (b.requireAuth === undefined || b.requireAuth === null ? true : !!b.requireAuth)
    if (kind === 'web' && fx.meta.authGating && !requireAuth && !wsAdmin())
      return err(res, 403, 'making an app reachable without signing in is a workspace admin action; ask a workspace admin to make it public under Settings → Sign-in')
    const sched = kind === 'job' ? describeSchedule(String(b.schedule ?? '')) : null
    if (kind === 'job' && !sched) return err(res, 400, 'invalid schedule: use "every 15 minutes", a five-field cron line like "0 9 * * 1-5", or rate(...) / cron(...)')
    const slug = slugFor(name)
    const a: App = {
      id: `a${Date.now()}`,
      name,
      slug,
      workspaceId: state.me.workspace.id,
      url: kind === 'job' ? '' : `https://${slug}.${fx.meta.baseDomain}`,
      kind,
      managedByConfig: [],
      hasIcon: false,
      runtime: kind === 'job' ? 'container' : ((b.runtime as App['runtime']) ?? 'container'),
      runtimeLabel: kind === 'job' || !b.runtime ? 'Container' : b.runtime === 'static' ? 'Static site' : b.runtime === 'serverless' ? 'Serverless' : 'Container',
      detectedRuntime: (b.detectedRuntime as App['detectedRuntime']) ?? 'container',
      runtimeReason: String(b.runtimeReason ?? ''),
      runtimeNotice: '',
      runtimeNoticeAt: null,
      staticMode: b.runtime === 'static' ? ((b.staticMode as App['staticMode']) || 'spa') : '',
      runtimes: fx.echo.runtimes,
      ownerId: state.me.id,
      ownerEmail: state.me.email,
      repoId: repo.id,
      repoFullName: repo.fullName,
      defaultBranch: repo.defaultBranch,
      rootDir: String(b.rootDir ?? ''),
      framework: fx.plan.framework,
      builder: (b.builder as App['builder']) ?? 'buildpacks',
      buildCommand: String(b.buildCommand ?? ''),
      startCommand: String(b.startCommand ?? ''),
      outputDir: String(b.outputDir ?? ''),
      port: Number(b.port ?? 8080),
      healthPath: String(b.healthPath ?? '/'),
      cpu: Number(b.cpu ?? 256) as App['cpu'],
      memoryMb: Number(b.memoryMb ?? 512),
      replicas: kind === 'job' ? 0 : (Number(b.replicas ?? 1) as App['replicas']),
      tier: b.tier === 'reliable' ? 'reliable' : 'standard',
      limits: b.tier === 'reliable' ? clone(fx.reliableLimits) : clone(fx.standardLimits),
      notify: true,
      hasDatabase: !!b.wantDatabase,
      database: b.wantDatabase ? freshDatabase() : undefined,
      hasCache: !!b.wantCache,
      requireAuth,
      hasStorage: !!b.wantStorage,
      storageRetentionDays: b.wantStorage ? Number(b.storageRetentionDays ?? 90) : 0,
      status: 'new',
      createdAt: now(),
      updatedAt: now(),
      latestDeployment: null,
    }
    if (kind === 'job' && sched) {
      const run: CronJob = { name: 'run', schedule: String(b.schedule), scheduleExpression: sched.expr, scheduleText: sched.text, command: a.startCommand, timeoutMinutes: Number(b.timeoutMinutes) || 60, enabled: true, createdBy: state.me.email, createdAt: now(), updatedAt: now() }
      a.job = run
      state.jobs[slug] = [run]
    }
    if (kind === 'web' && Array.isArray(b.jobs)) {
      state.jobs[slug] = (b.jobs as { name: string; schedule: string; command: string; timeoutMinutes?: number }[]).map((j) => {
        const sched = describeSchedule(j.schedule) ?? { expr: j.schedule, text: j.schedule }
        return { name: j.name, schedule: j.schedule, scheduleExpression: sched.expr, scheduleText: sched.text, command: j.command, timeoutMinutes: j.timeoutMinutes ?? 60, enabled: true, createdBy: state.me.email, createdAt: now(), updatedAt: now() }
      })
    }
    state.apps.push(a)
    if (state.billing[a.workspaceId]) state.billing[a.workspaceId].monthToDateUSD += 0.5
    repo.appName = name
    state.env[slug] = a.hasDatabase ? [{ key: 'DATABASE_URL', updatedBy: fx.meta.platform, updatedAt: now() }] : []
    state.runtimeLogs[slug] = []
    log(state.me.email, 'app.created', name, { repo: repo.fullName })
    if (kind === 'web' && fx.meta.authGating && !requireAuth) log(state.me.email, 'app.public', name, { at: 'create' })
    if (a.hasDatabase) log(state.me.email, 'database.provisioned', name)
    startDeployment(a, { trigger: 'push', by: 'github', sha: fx.plan.headSha, message: fx.plan.headMessage })
    return send(res, 201, a)
  }

  mm = p.match(/^\/api\/v1\/apps\/([^/]+)(?:\/(.*))?$/)
  if (mm) {
    const name = decodeURIComponent(mm[1])
    const rest = mm[2] ?? ''
    const a = app(name)
    if (!a) return err(res, 404, 'App not found.')
    const key = a.slug

    if (rest === '' && m === 'GET') return send(res, 200, a)
    if (rest === '' && m === 'PATCH') {
      const b = await body(req)
      const before = a.requireAuth
      if ('requireAuth' in b && before && !b.requireAuth && !wsAdmin())
        return err(res, 403, 'making an app reachable without signing in is a workspace admin action; ask a workspace admin to make it public under Settings → Sign-in')
      Object.assign(a, b)
      a.updatedAt = now()
      log(state.me.email, 'app.updated', name, b)
      if ('requireAuth' in b && before && !b.requireAuth) log(state.me.email, 'app.public', name, { at: 'settings' })
      if ('requireAuth' in b && b.requireAuth !== before && a.latestDeployment && a.status === 'active') {
        startDeployment(a, { trigger: 'manual', by: state.me.email, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: a.latestDeployment.commitMessage })
      }
      return send(res, 200, a)
    }
    if (rest === '' && m === 'DELETE') {
      a.status = 'deleting'
      log(state.me.email, 'app.deleted', name)
      setTimeout(() => {
        state.apps = state.apps.filter((x) => x !== a)
        const repo = state.repos.find((r) => r.id === a.repoId)
        if (repo) repo.appName = null
      }, 4000)
      return send(res, 202)
    }
    if (rest === 'deploy' && m === 'POST') {
      if (a.latestDeployment && ['queued', 'building', 'deploying'].includes(a.latestDeployment.status)) return err(res, 409, 'A deployment is already in progress.')
      if (billingBlock(res)) return
      return send(res, 202, startDeployment(a, { trigger: 'manual', by: state.me.email, sha: fx.plan.headSha, message: fx.plan.headMessage }))
    }
    if (rest === 'deployments' && m === 'GET') return send(res, 200, state.deployments[key] ?? [])
    const dm = rest.match(/^deployments\/(\d+)(?:\/(rollback|logs|cancel|override))?$/)
    if (dm) {
      const d = (state.deployments[key] ?? []).find((x) => x.number === Number(dm[1]))
      if (!d) return err(res, 404, 'Deployment not found.')
      if (!dm[2]) return send(res, 200, d)
      if (dm[2] === 'logs') return send(res, 200, { lines: buildLogFor(d), nextSince: null })
      if (dm[2] === 'cancel') {
        if (d.finishedAt) return err(res, 409, 'that deployment is not in progress')
        const building = d.buildStatus === 'pending' || d.buildStatus === 'running'
        if (building) d.buildStatus = 'failed'
        d.rolloutStatus = building ? 'skipped' : 'failed'
        d.status = 'failed'
        d.stackEvent = `Cancelled by ${state.me.email}; ${building ? 'the build was stopped' : 'CloudFormation is rolling back to the previous version, which keeps serving'}`
        d.finishedAt = now()
        log(state.me.email, 'deploy.cancel', name, { number: d.number })
        return send(res, 202, d)
      }
      if (dm[2] === 'override') {
        if (!wsAdmin()) return err(res, 403, 'Only workspace owners and admins can deploy a build the security scan kept off.')
        if (!d.scanBlocked) return err(res, 409, 'That deployment was not blocked by the security scan.')
        if (billingBlock(res)) return
        log(state.me.email, 'deployment.override', name, { number: d.number, blocked: d.scanBlocked }, a.workspaceId)
        const nd = startDeployment(a, { trigger: 'manual', by: state.me.email, sha: d.commitSha, message: d.commitMessage, override: true })
        nd.scanFindings = clone(d.scanFindings)
        nd.scanSummary = `Deployed by ${state.me.email} with the findings from #${d.number} still open. Each one below says what to update.`
        return send(res, 202, nd)
      }
      if (!d.imageUri) return err(res, 400, 'That deployment never built an image.')
      return send(res, 202, startDeployment(a, { trigger: 'rollback', by: state.me.email, image: d.imageUri, sha: d.commitSha, message: d.commitMessage }))
    }
    if (rest === 'logs') {
      const all = state.runtimeLogs[key] ?? []
      const since = url.searchParams.get('since')
      // Add a line now and then so "follow" has something to show.
      if (a.latestDeployment?.status === 'live' && Math.random() < 0.5) all.push({ ts: now(), message: ` GET / 200 in ${20 + Math.floor(Math.random() * 60)}ms` })
      const lines = since ? all.filter((l) => l.ts > since) : all.slice(-200)
      return send(res, 200, { lines, nextSince: all.length ? all[all.length - 1].ts : null })
    }
    if (rest === 'env' && m === 'GET') return send(res, 200, state.env[key] ?? [])
    if (rest === 'env' && m === 'PUT') {
      const b = await body(req)
      const vars = (b.vars ?? {}) as Record<string, string>
      const list = (state.env[key] ??= [])
      for (const k of Object.keys(vars)) {
        const existing = list.find((v) => v.key === k)
        if (existing) Object.assign(existing, { updatedBy: state.me.email, updatedAt: now() })
        else list.push({ key: k, updatedBy: state.me.email, updatedAt: now() })
      }
      list.sort((x, y) => x.key.localeCompare(y.key))
      log(state.me.email, 'env.set', name, { keys: Object.keys(vars) })
      return send(res, 200, list)
    }
    const em = rest.match(/^env\/(.+)$/)
    if (em && m === 'DELETE') {
      state.env[key] = (state.env[key] ?? []).filter((v) => v.key !== decodeURIComponent(em[1]))
      log(state.me.email, 'env.removed', name, { key: decodeURIComponent(em[1]) })
      return send(res, 204)
    }
    if (rest === 'database/resume' && m === 'POST') {
      if (!wsAdmin()) return err(res, 403, 'Workspace owners and admins can resume a database.')
      if (!a.hasDatabase || !a.database) return err(res, 404, 'That app has no database.')
      const last = state.resumes[key]
      if (last && Date.now() - new Date(last).getTime() < 24 * 3600_000) {
        const retryAfter = new Date(new Date(last).getTime() + 24 * 3600_000).toISOString()
        return send(res, 429, { error: `${a.name} was already resumed in the last 24 hours.`, retryAfter })
      }
      state.resumes[key] = now()
      a.database.state = 'ok'
      a.database.until = null
      a.database.reason = ''
      a.updatedAt = now()
      log(state.me.email, 'database.resume', name)
      return send(res, 202, { resumed: true })
    }
    if (rest === 'database' && m === 'POST') {
      a.hasDatabase = true
      a.database ??= freshDatabase()
      a.updatedAt = now()
      ;(state.env[key] ??= []).unshift({ key: 'DATABASE_URL', updatedBy: fx.meta.platform, updatedAt: now() })
      log(state.me.email, 'database.provisioned', name)
      if (a.latestDeployment) startDeployment(a, { trigger: 'manual', by: fx.meta.platform, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: a.latestDeployment.commitMessage })
      return send(res, 200, { provisioned: true })
    }
    if (rest === 'storage' || rest === 'cache') {
      const b = m === 'POST' ? await body(req) : {}
      if (rest === 'cache') a.hasCache = m === 'POST'
      else {
        a.hasStorage = m === 'POST'
        a.storageRetentionDays = m === 'POST' ? Number(b.retentionDays ?? 90) : 0
        a.storageBucket = m === 'POST' ? `airstrip-app-${a.slug}-123456789012` : undefined
      }
      a.updatedAt = now()
      log(state.me.email, `${rest}.${m === 'POST' ? 'enabled' : 'disabled'}`, name, b)
      if (a.latestDeployment) startDeployment(a, { trigger: 'manual', by: fx.meta.platform, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: a.latestDeployment.commitMessage })
      return send(res, 200, a)
    }
    if (rest === 'audit') return send(res, 200, state.audit.filter((e) => e.appName === name))

    // ---- custom domains
    if (rest === 'domains' && m === 'GET') return send(res, 200, state.domains[key] ?? [])
    if (rest === 'domains' && m === 'POST') {
      const b = await body(req)
      const domain = String(b.domain ?? '').trim().toLowerCase()
      if (!/^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(domain)) return err(res, 400, 'that is not a valid domain name')
      const list = (state.domains[key] ??= [])
      if (list.some((d) => d.domain === domain)) return err(res, 409, 'that domain is already added to this app')
      const tag = Math.random().toString(36).slice(2, 8)
      const d: Domain = {
        domain,
        status: 'pending',
        records: [
          { type: 'CNAME', name: domain, value: `${a.slug}.${fx.meta.baseDomain}`, purpose: 'route' },
          { type: 'CNAME', name: `_${tag}.${domain}`, value: `_${tag.split('').reverse().join('')}.acm-validations.aws`, purpose: 'certificate' },
        ],
        message: 'Waiting for the two records below. DNS changes can take up to an hour to show.',
        createdAt: now(),
        activatedAt: null,
      }
      list.push(d)
      log(state.me.email, 'domain.add', name, { domain })
      // Pretend the records show up: issuing after a while, then active.
      setTimeout(() => {
        if (!list.includes(d)) return
        d.status = 'issuing'
        d.message = 'Records found. Requesting the certificate; this usually takes a few minutes.'
      }, 20_000)
      setTimeout(() => {
        if (!list.includes(d)) return
        d.status = 'active'
        d.message = ''
        d.activatedAt = now()
      }, 40_000)
      return send(res, 201, d)
    }
    const dom = rest.match(/^domains\/(.+)$/)
    if (dom && m === 'DELETE') {
      const domain = decodeURIComponent(dom[1])
      const list = state.domains[key] ?? []
      if (!list.some((d) => d.domain === domain)) return err(res, 404, 'no such domain on this app')
      state.domains[key] = list.filter((d) => d.domain !== domain)
      log(state.me.email, 'domain.remove', name, { domain })
      return send(res, 204)
    }

    // ---- scheduled jobs
    if (rest === 'jobs' && m === 'GET') return send(res, 200, state.jobs[key] ?? [])
    if (rest === 'jobs/runs' && m === 'GET') return send(res, 200, (state.runs[key] ?? []).slice(0, Number(url.searchParams.get('limit') ?? 50)))
    if (rest === 'jobs' && m === 'POST') {
      const b = await body(req)
      const jobName = String(b.name ?? '').toLowerCase()
      if (!/^[a-z0-9][a-z0-9-]{0,19}$/.test(jobName)) return err(res, 400, 'invalid job: the name is lowercase letters, digits and dashes, up to 20 characters')
      const list = (state.jobs[key] ??= [])
      if (list.some((j) => j.name === jobName)) return err(res, 409, 'already exists')
      const sched = describeSchedule(String(b.schedule ?? ''))
      if (!sched) return err(res, 400, 'invalid schedule: use "every 15 minutes", a five-field cron line like "0 9 * * 1-5", or rate(...) / cron(...)')
      if (!String(b.command ?? '').trim()) return err(res, 400, 'invalid job: the command is empty')
      const job: CronJob = { name: jobName, schedule: String(b.schedule), scheduleExpression: sched.expr, scheduleText: sched.text, command: String(b.command).trim(), timeoutMinutes: Number(b.timeoutMinutes) || 60, enabled: true, createdBy: state.me.email, createdAt: now(), updatedAt: now() }
      list.push(job)
      log(state.me.email, 'job.create', name, { job: job.name, schedule: job.scheduleText, command: job.command })
      if (a.latestDeployment) startDeployment(a, { trigger: 'manual', by: state.me.email, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: 'Update scheduled jobs' })
      return send(res, 201, job)
    }
    if (rest.startsWith('jobs/')) {
      const [, jobName, action] = rest.split('/')
      const list = state.jobs[key] ?? []
      const job = list.find((j) => j.name === jobName)
      if (!job) return err(res, 404, 'not found')
      if (m === 'PATCH') {
        const b = await body(req)
        if (b.schedule !== undefined) {
          const sched = describeSchedule(String(b.schedule))
          if (!sched) return err(res, 400, 'invalid schedule')
          job.schedule = String(b.schedule)
          job.scheduleExpression = sched.expr
          job.scheduleText = sched.text
        }
        if (b.command !== undefined) job.command = String(b.command)
        if (b.timeoutMinutes !== undefined) job.timeoutMinutes = Number(b.timeoutMinutes)
        if (b.enabled !== undefined) job.enabled = !!b.enabled
        job.updatedAt = now()
        if (a.kind === 'job' && job.name === 'run') {
          a.job = { ...job }
          a.updatedAt = now()
          if (a.latestDeployment) startDeployment(a, { trigger: 'manual', by: state.me.email, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: 'Update scheduled jobs' })
        }
        log(state.me.email, 'job.update', name, { job: job.name, schedule: job.scheduleText, enabled: job.enabled })
        return send(res, 200, job)
      }
      if (m === 'DELETE') {
        if (a.kind === 'job' && jobName === 'run') return err(res, 400, 'invalid job: this app is the job; pause it instead, or delete the app')
        state.jobs[key] = list.filter((j) => j.name !== jobName)
        log(state.me.email, 'job.delete', name, { job: jobName })
        return send(res, 204)
      }
      if (m === 'POST' && action === 'run') {
        if (!a.latestDeployment?.imageUri) return err(res, 400, 'that deployment never produced an image')
        const taskId = Array.from({ length: 32 }, () => '0123456789abcdef'[Math.floor(Math.random() * 16)]).join('')
        const run: CronRun = { taskId, job: job.name, trigger: 'manual', triggeredBy: state.me.email, status: 'running', exitCode: null, reason: '', startedAt: now(), stoppedAt: null }
        ;(state.runs[key] ??= []).unshift(run)
        state.runtimeLogs[key] ??= []
        setTimeout(() => {
          const fail = job.command.includes('fail')
          run.status = fail ? 'failed' : 'succeeded'
          run.exitCode = fail ? 1 : 0
          run.reason = fail ? 'exited with code 1' : ''
          run.stoppedAt = now()
        }, 6000)
        log(state.me.email, 'job.run', name, { job: job.name, task: taskId })
        return send(res, 202, run)
      }
    }

    // ---- metrics + notify
    if (rest === 'metrics') return send(res, 200, fx.metricsFor((url.searchParams.get('range') as '1h') || '1h', name.length))
    if (rest === 'egress' && !state.me.operator) return err(res, 403, 'Operators only.')
    if (rest === 'egress') return send(res, 200, fx.egressFor((url.searchParams.get('range') as '1h') || '1h', name.length))
    if (rest === 'notify' && m === 'PUT') {
      const b = await body(req)
      a.notify = !!b.on
      log(state.me.email, 'notifications.app', name, { on: a.notify })
      return send(res, 200, a)
    }

    // ---- redis flush = restart with the same image
    if (rest === 'cache/flush' && m === 'POST') {
      if (!a.hasCache) return err(res, 409, 'that add-on is not attached to this app')
      if (!a.latestDeployment?.imageUri) return err(res, 400, 'nothing is live yet')
      const d = startDeployment(a, { trigger: 'manual', by: state.me.email, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: 'Flush Redis (restart)' })
      log(state.me.email, 'cache.flush', name, { deployment: d.number })
      return send(res, 202, d)
    }

    // ---- database tab
    if (rest.startsWith('db/')) {
      if (!a.hasDatabase) return err(res, 409, 'that add-on is not attached to this app')
      if (rest === 'db/tables') return send(res, 200, fx.dbTables)
      const rm = rest.match(/^db\/tables\/([^/]+)\/rows$/)
      if (rm) {
        const [schema, tname] = decodeURIComponent(rm[1]).includes('.') ? decodeURIComponent(rm[1]).split('.') : ['public', decodeURIComponent(rm[1])]
        const t = fx.dbTables.find((x) => x.schema === schema && x.name === tname)
        if (!t) return err(res, 404, 'no such table or column')
        const limit = Math.min(500, Number(url.searchParams.get('limit') || 50))
        const offset = Number(url.searchParams.get('offset') || 0)
        const sort = url.searchParams.get('sort')
        if (sort && !t.columns.some((c) => c.name === sort)) return err(res, 404, 'no such table or column')
        let rows = mockRows(t, offset, limit + 1)
        if (sort) {
          const i = t.columns.findIndex((c) => c.name === sort)
          const dir = url.searchParams.get('dir') === 'desc' ? -1 : 1
          rows = rows.sort((x, y) => dir * String(x[i] ?? '').localeCompare(String(y[i] ?? ''), 'en', { numeric: true }))
        }
        const truncated = rows.length > limit
        rows = rows.slice(0, limit)
        return send(res, 200, { table: t, result: { columns: t.columns.map((c) => ({ name: c.name, type: c.type })), rows, rowCount: rows.length, truncated, command: 'SELECT', durationMs: 4 + Math.floor(Math.random() * 12) }, offset })
      }
      if (rest === 'db/query' && m === 'POST') {
        const b = await body(req)
        const sql = String(b.sql ?? '').trim()
        const write = !!b.write
        await new Promise((r) => setTimeout(r, 300))
        const r = mockQuery(sql, write)
        log(state.me.email, write ? 'db.write' : 'db.query', name, { sql: sql.slice(0, 2000), write, ...(typeof r === 'string' ? { error: r } : { command: r.command, rows: r.rowCount }) })
        if (typeof r === 'string') return err(res, 400, r)
        return send(res, 200, r)
      }
      return err(res, 404, 'Not found.')
    }

    // ---- storage tab
    if (rest.startsWith('storage/')) {
      if (!a.hasStorage) return err(res, 409, 'that add-on is not attached to this app')
      const objs = (state.objects[key] ??= [])
      const bucket = a.storageBucket ?? `airstrip-app-${a.slug}-123456789012`
      if (rest === 'storage/objects' && m === 'GET') {
        let prefix = (url.searchParams.get('prefix') ?? '').replace(/^\/+/, '')
        if (prefix && !prefix.endsWith('/')) prefix += '/'
        const prefixes = new Set<string>()
        const here: MockObject[] = []
        for (const o of objs) {
          if (!o.key.startsWith(prefix) || o.key === prefix) continue
          const rest2 = o.key.slice(prefix.length)
          const slash = rest2.indexOf('/')
          if (slash >= 0) prefixes.add(prefix + rest2.slice(0, slash + 1))
          else here.push(o)
        }
        return send(res, 200, { bucket, prefix, prefixes: [...prefixes].sort(), objects: here.map(({ body: _b, ...o }) => o), nextToken: '' })
      }
      if (rest === 'storage/object' && m === 'GET') {
        const o = objs.find((x) => x.key === url.searchParams.get('key'))
        if (!o) return err(res, 404, 'no such object')
        const { body: _b, ...info } = o
        return send(res, 200, info)
      }
      if (rest === 'storage/presign' && m === 'POST') {
        const b = await body(req)
        const key = String(b.key ?? '')
        const method = String(b.method ?? '').toUpperCase()
        if (!key || key.includes('..') || key.startsWith('/')) return err(res, 400, 'bad key')
        if (method === 'GET' && !objs.some((x) => x.key === key)) return err(res, 404, 'no such object')
        log(state.me.email, method === 'PUT' ? 'storage.upload' : 'storage.download', name, { key })
        return send(res, 200, { url: `/__mock-s3/${bucket}/${key.split('/').map(encodeURIComponent).join('/')}?app=${key}`, method, expiresAt: new Date(Date.now() + 120_000).toISOString() })
      }
      if (rest === 'storage/folders' && m === 'POST') {
        const b = await body(req)
        const prefix = String(b.prefix ?? '').replace(/^\/+|\/+$/g, '') + '/'
        if (prefix === '/') return err(res, 400, 'bad folder name')
        if (!objs.some((x) => x.key === prefix)) objs.push({ key: prefix, size: 0, lastModified: now(), etag: '', contentType: 'application/x-directory' })
        log(state.me.email, 'storage.folder', name, { prefix })
        return send(res, 201, { prefix })
      }
      if (rest === 'storage/delete' && m === 'POST') {
        const b = await body(req)
        const keys = (b.keys ?? []) as string[]
        const before = objs.length
        state.objects[key] = objs.filter((o) => !keys.some((k) => o.key === k || (k.endsWith('/') && o.key.startsWith(k))))
        const deleted = before - state.objects[key].length
        log(state.me.email, 'storage.delete', name, { count: deleted, keys: keys.slice(0, 20) })
        return send(res, 200, { deleted })
      }
      return err(res, 404, 'Not found.')
    }
    return err(res, 404, 'Not found.')
  }

  // ---- the fake S3 that presigned URLs point at
  if (p.startsWith('/__mock-s3/')) {
    const [, , bucket, ...parts] = p.split('/')
    const key = parts.map(decodeURIComponent).join('/')
    const appName = url.searchParams.get('app') ?? ''
    const objs = (state.objects[appName] ??= [])
    if (m === 'PUT') {
      const chunks: Buffer[] = []
      for await (const c of req) chunks.push(c as Buffer)
      const buf = Buffer.concat(chunks)
      const existing = objs.find((o) => o.key === key)
      const o: MockObject = { key, size: buf.length, lastModified: now(), etag: Math.random().toString(16).slice(2, 10), contentType: String(req.headers['content-type'] ?? 'application/octet-stream'), body: buf }
      if (existing) Object.assign(existing, o)
      else objs.unshift(o)
      res.setHeader('ETag', `"${o.etag}"`)
      return send(res, 200)
    }
    if (m === 'GET') {
      const o = objs.find((x) => x.key === key)
      if (!o) return err(res, 404, `no such object in ${bucket}`)
      res.statusCode = 200
      res.setHeader('Content-Type', o.contentType)
      res.setHeader('Content-Disposition', `attachment; filename="${key.split('/').pop()}"`)
      return res.end(o.body ?? Buffer.from(`(mock contents of ${key}, ${o.size} bytes on the real bucket)`))
    }
    return err(res, 405, 'Method not allowed.')
  }

  // ---- workspace: GitHub installations, billing, delete
  if (p === '/api/v1/workspace/github' && m === 'GET')
    return send(res, 200, { appSlug: fx.meta.githubAppSlug, installUrl: fx.meta.githubInstallUrl, installations: state.installations[state.me.workspace.id] ?? [], claimable: clone(state.claimable) })
  mm = p.match(/^\/api\/v1\/workspace\/github\/(\d+)\/claim$/)
  if (mm && m === 'POST') {
    if (!wsAdmin()) return err(res, 403, 'Workspace owners and admins only.')
    const id = Number(mm[1])
    const c = state.claimable.find((x) => x.id === id)
    if (!c) return err(res, 404, 'That installation is not waiting to be claimed.')
    state.claimable = state.claimable.filter((x) => x.id !== id)
    ;(state.installations[state.me.workspace.id] ??= []).push({ id: c.id, account: c.account, accountType: c.accountType, repos: 0, installedAt: c.installedAt, suspended: false })
    log(state.me.email, 'github.claim', null, { installation: id, account: c.account })
    return send(res, 204)
  }
  mm = p.match(/^\/api\/v1\/workspace\/github\/(\d+)$/)
  if (mm && m === 'DELETE') {
    if (!wsAdmin()) return err(res, 403, 'Workspace owners and admins only.')
    const id = Number(mm[1])
    const list = state.installations[state.me.workspace.id] ?? []
    if (!list.some((i) => i.id === id)) return err(res, 404, 'no such installation')
    const repoIds = new Set(state.repos.filter((r) => r.installationId === id).map((r) => r.id))
    const apps = workspaceApps().filter((a) => repoIds.has(a.repoId)).map((a) => a.name)
    if (apps.length) return send(res, 409, { error: 'apps still deploy through this installation', apps })
    state.installations[state.me.workspace.id] = list.filter((i) => i.id !== id)
    log(state.me.email, 'github.detach', null, { installation: id })
    return send(res, 204)
  }
  if (p === '/api/v1/workspace/billing' && m === 'GET') return send(res, 200, billingFor(state.me.workspace.id))
  if (p.startsWith('/api/v1/workspace/billing/')) {
    if (state.me.workspace.role !== 'owner') return err(res, 403, 'Only workspace owners can change billing.')
    if (!mockBilling) return err(res, 409, 'billing is not configured on this installation')
    const b = state.billing[state.me.workspace.id]
    if (p === '/api/v1/workspace/billing/setup-intent' && m === 'POST') return send(res, 200, { clientSecret: `seti_mock_${Date.now()}_secret_mock` })
    if (p === '/api/v1/workspace/billing/payment-method' && m === 'POST') {
      const bd = await body(req)
      if (!String(bd.paymentMethodId ?? '').startsWith('pm_')) return err(res, 400, 'that is not a payment method id')
      b.paymentMethod = { brand: 'visa', last4: '4242', expMonth: 8, expYear: 2029 }
      log(state.me.email, 'billing.card', null, { last4: '4242' })
      return send(res, 200, billingFor(state.me.workspace.id))
    }
    if (p === '/api/v1/workspace/billing/cap' && m === 'PUT') {
      const bd = await body(req)
      const cap = Number(bd.capUSD)
      if (!Number.isFinite(cap) || cap < 20 || cap > 500) return err(res, 400, 'the cap is between $20 and $500')
      b.capUSD = cap
      log(state.me.email, 'billing.cap', null, { capUSD: cap })
      return send(res, 200, billingFor(state.me.workspace.id))
    }
    if (p === '/api/v1/workspace/billing/overages' && m === 'PUT') {
      const bd = await body(req)
      if (typeof bd.allowOverages !== 'boolean') return err(res, 400, 'allowOverages is required')
      b.allowOverages = bd.allowOverages
      return send(res, 200, billingFor(state.me.workspace.id))
    }
  }
  if (p === '/api/v1/workspace' && m === 'DELETE') {
    if (state.me.workspace.role !== 'owner') return err(res, 403, 'Only the owner can delete the workspace.')
    if (workspaceApps().length) return err(res, 409, `${state.me.workspace.name} still has apps. Delete them first, then delete the workspace.`)
    const id = state.me.workspace.id
    state.workspaces = state.workspaces.filter((w) => w.id !== id)
    delete state.members[id]
    delete state.invites[id]
    log(state.me.email, 'workspace.delete', null, { workspace: state.me.workspace.slug }, id)
    state.me.workspace = clone(state.workspaces[0])
    return send(res, 204)
  }

  // ---- workspace admin: notifications and activity of the workspace you are in
  if (p.startsWith('/api/v1/workspace/') && !wsAdmin()) return err(res, 403, 'Workspace owners and admins only.')
  if (p === '/api/v1/workspace/notifications' && m === 'GET') return send(res, 200, { slackConfigured: mockSlack })
  if (p === '/api/v1/workspace/notifications/slack' && m === 'PUT') {
    const b = await body(req)
    const u = String(b.webhookUrl ?? '').trim()
    if (u && !u.startsWith('https://hooks.slack.com/')) return err(res, 400, 'that is not a Slack incoming webhook URL')
    mockSlack = !!u
    log(state.me.email, 'notifications.slack', null, { configured: mockSlack })
    return send(res, 200, { slackConfigured: mockSlack })
  }
  if (p === '/api/v1/workspace/notifications/slack/test' && m === 'POST') return mockSlack ? send(res, 204) : err(res, 409, 'no Slack webhook is configured')
  if (p === '/api/v1/workspace/audit')
    return send(res, 200, state.audit.filter((e) => state.auditWorkspace[e.id] === state.me.workspace.id).slice(0, Number(url.searchParams.get('limit') ?? 200)))

  // ---- operator: platform-wide, every workspace
  if (p.startsWith('/api/v1/operator/') && !state.me.operator) return err(res, 403, 'Operators only.')
  const opWs = ({ role: _r, ...w }: Workspace) => ({ ...w, members: (state.members[w.id] ?? []).length, apps: state.apps.filter((a) => a.workspaceId === w.id).length, billingExempt: !!state.billing[w.id]?.exempt })
  if (p === '/api/v1/operator/workspaces' && m === 'GET') return send(res, 200, state.workspaces.map(opWs))
  mm = p.match(/^\/api\/v1\/operator\/workspaces\/([^/]+)\/billing$/)
  if (mm && m === 'PUT') {
    const ws = state.workspaces.find((w) => w.id === decodeURIComponent(mm![1]))
    if (!ws) return err(res, 404, 'No such workspace.')
    const b = await body(req)
    ;(state.billing[ws.id] ??= { paymentMethod: null, capUSD: 25, monthToDateUSD: 0, exempt: false }).exempt = !!b.exempt
    log(state.me.email, 'billing.exempt', null, { workspace: ws.slug, exempt: !!b.exempt }, ws.id)
    return send(res, 200, opWs(ws))
  }
  if (p === '/api/v1/operator/database' && m === 'GET') return send(res, 200, operatorDatabase())
  mm = p.match(/^\/api\/v1\/operator\/database\/([^/]+)\/(lift|cooldown|suspend)$/)
  if (mm && m === 'POST') {
    const a = state.apps.find((x) => x.slug === decodeURIComponent(mm![1]))
    if (!a || !a.hasDatabase || !a.database) return err(res, 404, 'That app has no database.')
    const db = a.database
    if (mm[2] === 'lift') {
      db.state = 'ok'
      db.until = null
      db.reason = ''
    } else if (mm[2] === 'cooldown') {
      db.state = 'cooldown'
      db.until = new Date(Date.now() + 60 * 60_000).toISOString()
      db.reason = 'Your database was cooled down. New connections are refused until the cooldown ends, or until a workspace admin resumes it; the ones already open keep working.'
    } else {
      db.state = 'suspended'
      db.until = null
      db.reason = 'Your database was suspended. Connections stay closed until a workspace admin resumes it.'
    }
    a.updatedAt = now()
    log(state.me.email, `database.${mm[2]}`, a.name, {}, a.workspaceId)
    return send(res, 204)
  }
  if (p === '/api/v1/operator/users' && m === 'GET') return send(res, 200, state.users)
  mm = p.match(/^\/api\/v1\/operator\/users\/(.+)$/)
  if (mm && m === 'PATCH') {
    const u = state.users.find((x) => x.id === decodeURIComponent(mm![1]))
    if (!u) return err(res, 404, 'User not found.')
    if (u.id === state.me.id) return err(res, 409, 'You cannot change your own operator access.')
    const b = await body(req)
    u.operator = !!b.operator
    log(state.me.email, 'user.operator', null, { login: u.login, operator: u.operator })
    return send(res, 200, u)
  }
  if (p === '/api/v1/operator/audit') return send(res, 200, state.audit.slice(0, Number(url.searchParams.get('limit') ?? 200)))
  if (p === '/api/v1/mock/reset' && m === 'POST') {
    state = seed()
    seedInProgress()
    mockBilling = false
    mockFlags = { ...defaultFeatures }
    return send(res, 204)
  }
  // Flip feature flags: {"app-sign-in-gating": true, "custom-domains": false}. Unknown keys are served as given. GET reads them.
  if (p === '/api/v1/mock/flags') {
    if (m === 'POST') {
      const b = await body(req)
      for (const [k, v] of Object.entries(b)) mockFlags[k] = !!v
    }
    return send(res, 200, mockFlags)
  }
  // Turn Stripe on or off: {configured: true|false}. Optional {status: 'no_card'|'capped'|'ok'} shapes the current workspace.
  if (p === '/api/v1/mock/billing' && m === 'POST') {
    const b = await body(req)
    if ('configured' in b) mockBilling = !!b.configured
    const w = state.billing[state.me.workspace.id]
    if (b.status === 'no_card') w.paymentMethod = null
    if (b.status === 'capped') {
      w.paymentMethod ??= { brand: 'visa', last4: '4242', expMonth: 8, expYear: 2029 }
      w.monthToDateUSD = w.capUSD
    }
    if (b.status === 'ok') {
      w.paymentMethod ??= { brand: 'visa', last4: '4242', expMonth: 8, expYear: 2029 }
      w.monthToDateUSD = Math.min(w.monthToDateUSD, w.capUSD - 1)
    }
    return send(res, 200, billingFor(state.me.workspace.id))
  }
  // Set this workspace's scan policy in one call, for stories and screenshots:
  // POST /api/v1/mock/scan/blocked blocks both kinds, /warned warns about both.
  const sc = p.match(/^\/api\/v1\/mock\/scan\/(blocked|warned)$/)
  if (sc && m === 'POST') {
    const value = sc[1] === 'blocked' ? 'block' : 'warn'
    const ws = state.workspaces.find((w) => w.id === state.me.workspace.id)!
    ws.scanVulnerabilities = value
    ws.scanSecrets = value
    state.me.workspace.scanVulnerabilities = value
    state.me.workspace.scanSecrets = value
    return send(res, 200, ws)
  }
  // Pretend the GitHub App was (un)installed for the current workspace: POST /api/v1/mock/github/{installed|none}.
  const gh = p.match(/^\/api\/v1\/mock\/github\/(installed|none)$/)
  if (gh && m === 'POST') {
    state.installations[state.me.workspace.id] = gh[1] === 'none' ? [] : clone(fx.githubStatus.installations)
    return send(res, 204)
  }
  // One call per scene, for stories and screenshots:
  // POST /api/v1/mock/state/{db-ok|db-cooldown|db-suspended|db-full|resume-used|claimable|no-claimable|sole-owner|shared-owner}
  const st = p.match(/^\/api\/v1\/mock\/state\/([a-z-]+)$/)
  if (st && m === 'POST') {
    const a = state.apps[1]
    const owners = state.members[state.me.workspace.id] ?? []
    switch (st[1]) {
      case 'db-ok':
        a.database = clone(fx.database)
        break
      case 'db-cooldown':
        a.database = clone(fx.databaseCooldown)
        break
      case 'db-suspended':
        a.database = clone(fx.databaseSuspended)
        break
      case 'db-full':
        a.database = clone(fx.databaseReadOnly)
        break
      case 'resume-used':
        state.resumes[a.slug] = now()
        break
      case 'claimable':
        state.claimable = clone(fx.githubClaimable.claimable)
        break
      case 'no-claimable':
        state.claimable = []
        break
      case 'sole-owner':
        for (const x of owners) if (x.userId !== state.me.id) x.role = 'member'
        break
      case 'shared-owner':
        for (const x of owners) if (x.userId !== state.me.id) x.role = 'owner'
        break
      default:
        return err(res, 404, `No mock state called ${st[1]}.`)
    }
    return send(res, 204)
  }
  // View the mock as a plain member of acme who is not an operator and owns
  // every sample app (for screenshots without admin chrome), or back as the
  // owner-and-operator.
  const asm = p.match(/^\/api\/v1\/mock\/as\/(member|admin)$/)
  if (asm && m === 'POST') {
    state.me = clone(asm[1] === 'member' ? fx.member : fx.admin)
    for (const a of state.apps) {
      a.ownerId = state.me.id
      a.ownerEmail = state.me.email
    }
    return send(res, 200, state.me)
  }
  return err(res, 404, 'Not found.')
}

// ---- database helpers -----------------------------------------------------

function mockRows(t: (typeof fx.dbTables)[number], offset: number, limit: number): (string | null)[][] {
  if (t.name === 'users') return fx.userRows(offset, limit)
  if (t.name === 'items') return fx.itemRows(offset, limit)
  return Array.from({ length: Math.max(0, Math.min(limit, t.rows - offset)) }, (_, i) => {
    const n = offset + i + 1
    return t.columns.map((c) => {
      if (c.primaryKey) return c.type === 'uuid' ? `0000${n.toString(16).padStart(4, '0')}-5e55-4e55-9a1b-${String(n).padStart(12, '0')}` : String(n)
      if (c.type.startsWith('timestamp')) return new Date(Date.now() - n * 7_200_000).toISOString().replace('T', ' ').replace('Z', '+00')
      if (c.type === 'boolean') return n % 3 === 0 ? 'f' : 't'
      if (c.type === 'bigint') return String((n * 31) % 1200)
      if (c.name === 'plan') return ['free', 'team', 'business'][n % 3]
      return c.nullable && n % 5 === 0 ? null : `${c.name} ${n}`
    })
  })
}

/** Just enough SQL to make the console feel real without a database. */
function mockQuery(sql: string, write: boolean) {
  const lower = sql.toLowerCase().replace(/;\s*$/, '')
  const writeCmd = lower.match(/^(update|delete|insert|create|drop|alter|truncate)\b/)
  if (writeCmd && !write) return 'This statement would change data. Switch to Read and write to run it.'
  if (lower.includes('pg_sleep')) return 'Cancelled: the statement ran longer than 5s.'
  if (/syntax error/.test(lower) || lower.startsWith('selec ')) return 'syntax error at or near "selec" (at character 1)'
  if (writeCmd) {
    const cmd = writeCmd[1].toUpperCase()
    return { columns: [], rows: [], rowCount: cmd === 'UPDATE' || cmd === 'DELETE' ? 1 + Math.floor(Math.random() * 4) : cmd === 'INSERT' ? 1 : 0, truncated: false, command: cmd === 'INSERT' ? 'INSERT' : cmd, durationMs: 6 }
  }
  const from = lower.match(/from\s+(?:public\.)?"?(\w+)"?/)
  const t = from ? fx.dbTables.find((x) => x.name === from[1]) : null
  if (/count\(/.test(lower) && t) {
    return { columns: [{ name: 'count', type: 'bigint' }], rows: [[String(t.rows)]], rowCount: 1, truncated: false, command: 'SELECT', durationMs: 3 }
  }
  if (/group by/.test(lower)) return { ...fx.aggregateResult, durationMs: 12 }
  if (t) {
    const lim = Number((lower.match(/limit\s+(\d+)/) ?? [])[1] ?? 50)
    const rows = mockRows(t, 0, Math.min(lim, 500) + 1)
    const truncated = rows.length > Math.min(lim, 500)
    return { columns: t.columns.map((c) => ({ name: c.name, type: c.type })), rows: rows.slice(0, Math.min(lim, 500)), rowCount: Math.min(rows.length, Math.min(lim, 500)), truncated, command: 'SELECT', durationMs: 9 }
  }
  if (lower.startsWith('select')) {
    return { columns: [{ name: '?column?', type: 'text' }], rows: [['(mock) no such table in the fixtures: try users, items, accounts or sessions']], rowCount: 1, truncated: false, command: 'SELECT', durationMs: 1 }
  }
  return `syntax error at or near "${sql.split(/\s+/)[0]}" (at character 1)`
}

/** A small stand-in for the control plane's schedule parser: the presets the UI emits, nothing more. */
function describeSchedule(input: string): { expr: string; text: string } | null {
  const s = input.trim().toLowerCase()
  const every = /^every (\d+) (minutes|hours|days)$/.exec(s)
  if (every) return { expr: `rate(${every[1]} ${every[2]})`, text: s }
  if (s === 'every hour') return { expr: 'rate(1 hour)', text: s }
  const f = s.split(/\s+/)
  if (f.length !== 5) return /^(rate|cron)\(.+\)$/.test(s) ? { expr: s, text: s } : null
  const [mi, h, , , dow] = f
  const at = `${h.padStart(2, '0')}:${mi.padStart(2, '0')} UTC`
  const names = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
  if (h === '*') return { expr: `cron(${mi} * * * ? *)`, text: `every hour at :${mi.padStart(2, '0')}` }
  if (dow === '*') return { expr: `cron(${mi} ${h} * * ? *)`, text: `every day at ${at}` }
  if (dow === '1-5') return { expr: `cron(${mi} ${h} ? * MON-FRI *)`, text: `every weekday at ${at}` }
  if (/^[0-6]$/.test(dow)) return { expr: `cron(${mi} ${h} ? * ${names[Number(dow)].slice(0, 3).toUpperCase()} *)`, text: `every ${names[Number(dow)]} at ${at}` }
  return { expr: `cron(${mi} ${h} ? * ${dow} *)`, text: `cron(${mi} ${h} ? * ${dow} *)` }
}
