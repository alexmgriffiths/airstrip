// A dev-only, in-memory stand-in for the Go control plane so the UI can be
// driven end to end without AWS, Postgres or GitHub. Enabled with
// `npm run dev:mock`. Never part of the production bundle: this is a Vite
// server middleware, and the data comes from src/fixtures.ts.
//
// It follows docs/API.md closely enough for every screen: sign in / out,
// repos and plan detection, app create / update / delete, deployments that
// advance queued → building → deploying → live on a timer, rollback, build
// and runtime logs, env vars, add-ons, audit, and the admin endpoints.

import type { IncomingMessage, ServerResponse } from 'node:http'
import type { Plugin } from 'vite'
import type { AllowRule, App, AuditEvent, Deployment, EnvVar, LogLine, Repo, User } from '../src/api/types.ts'
import * as fx from '../src/fixtures.ts'

type State = {
  signedIn: boolean
  me: User
  users: User[]
  repos: Repo[]
  apps: App[]
  deployments: Record<string, Deployment[]>
  env: Record<string, EnvVar[]>
  audit: AuditEvent[]
  allowlist: AllowRule[]
  runtimeLogs: Record<string, LogLine[]>
  buildStarted: Record<string, number>
}

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T
const now = () => new Date().toISOString()

function seed(): State {
  const apps = clone(fx.apps)
  // Seed echo as live (not mid-build) so the first thing you see is calm.
  apps[0].latestDeployment = clone(fx.liveDeployment)
  return {
    signedIn: true,
    me: clone(fx.admin),
    users: clone(fx.users),
    repos: clone(fx.repos),
    apps,
    deployments: {
      echo: clone(fx.deployments.filter((d: Deployment) => d.number !== 15)),
      'sandbox-hello': [clone(fx.hello.latestDeployment!)],
    },
    env: { echo: clone(fx.envVars), 'sandbox-hello': [] },
    audit: clone(fx.audit),
    allowlist: clone(fx.allowlist),
    runtimeLogs: { echo: clone(fx.runtimeLogs), 'sandbox-hello': [] },
    buildStarted: {},
  }
}

let state = seed()
let nextAudit = 100

function log(actor: string, action: string, appName: string | null, detail: Record<string, unknown> = {}) {
  state.audit.unshift({ id: nextAudit++, at: now(), actorEmail: actor, action, appName, detail })
}

function app(name: string): App | undefined {
  return state.apps.find((a) => a.name === name)
}

/** Kick off a deployment and walk it through the phases on a timer. */
function startDeployment(a: App, opts: { trigger: Deployment['trigger']; by: string; image?: string; sha?: string; message?: string }) {
  const list = (state.deployments[a.name] ??= [])
  const number = (list[0]?.number ?? 0) + 1
  const d: Deployment = {
    id: `${a.name}-d${number}`,
    appId: a.id,
    number,
    commitSha: opts.sha ?? Array.from({ length: 40 }, () => '0123456789abcdef'[Math.floor(Math.random() * 16)]).join(''),
    commitMessage: opts.message ?? `Mock ${opts.trigger} deployment #${number}`,
    trigger: opts.trigger,
    triggeredBy: opts.by,
    status: 'queued',
    buildStatus: 'pending',
    rolloutStatus: 'pending',
    imageUri: opts.image ?? '',
    scanPassed: null,
    stackEvent: '',
    startedAt: now(),
    finishedAt: null,
  }
  list.unshift(d)
  a.latestDeployment = d
  a.status = 'active'
  a.updatedAt = now()
  state.buildStarted[d.id] = Date.now()
  log(opts.by, 'deployment.started', a.name, { number, trigger: opts.trigger })

  const fail = /fail/i.test(d.commitMessage)
  const step = (ms: number, fn: () => void) => setTimeout(fn, ms)
  step(2500, () => {
    d.status = 'building'
    d.buildStatus = 'running'
  })
  step(9000, () => {
    if (fail) {
      d.status = 'failed'
      d.buildStatus = 'failed'
      d.scanPassed = false
      d.rolloutStatus = 'skipped'
      d.finishedAt = now()
      log('github', 'deployment.failed', a.name, { number, reason: 'scan' })
      return
    }
    d.buildStatus = 'succeeded'
    d.scanPassed = true
    d.imageUri = d.imageUri || `416417338600.dkr.ecr.us-east-1.amazonaws.com/runway/${a.name}@sha256:${d.commitSha.slice(0, 12)}…`
    d.status = 'deploying'
    d.rolloutStatus = 'running'
    d.stackEvent = 'ECS deployment in progress: 0 of 1 tasks healthy'
  })
  step(16000, () => {
    if (fail) return
    d.status = 'live'
    d.rolloutStatus = 'succeeded'
    d.stackEvent = ''
    d.finishedAt = now()
    for (const other of list) if (other !== d && other.status === 'live') other.status = 'superseded'
    a.updatedAt = now()
    log('github', 'deployment.live', a.name, { number })
    ;(state.runtimeLogs[a.name] ??= []).push({ ts: now(), message: ` ✓ Ready in ${400 + Math.floor(Math.random() * 600)}ms` })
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
    name: 'runway-mock-api',
    configureServer(server) {
      server.config.logger.info('  ➜  mock API: serving /api/v1 from src/fixtures.ts (no Go control plane needed)')
      server.middlewares.use(async (req, res, next) => {
        const url = new URL(req.url ?? '/', 'http://localhost')
        const p = url.pathname
        const m = req.method ?? 'GET'
        if (!p.startsWith('/api/') && !p.startsWith('/auth/')) return next()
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
  if (p === '/api/v1/meta') return send(res, 200, fx.meta)
  if (!state.signedIn) return err(res, 401, 'Sign in first.')
  if (p === '/api/v1/me') return send(res, 200, state.me)

  // ---- repos
  if (p === '/api/v1/repos') return send(res, 200, state.repos)
  let mm = p.match(/^\/api\/v1\/repos\/(\d+)\/plan$/)
  if (mm) {
    const repo = state.repos.find((r) => r.id === Number(mm![1]))
    if (!repo) return err(res, 404, 'Repository not found.')
    if (!repo.allowed) return err(res, 403, 'This repository is not on the allowlist.')
    await new Promise((r) => setTimeout(r, 600))
    const isStatic = /hello/.test(repo.name)
    return send(res, 200, isStatic ? { ...fx.plan, framework: 'static', builder: 'static', buildCommand: '', startCommand: '', outputDir: 'public', notes: ['No package.json; serving files as they are.'] } : fx.plan)
  }

  // ---- apps
  if (p === '/api/v1/apps' && m === 'GET') return send(res, 200, state.me.role === 'admin' ? state.apps : state.apps.filter((a) => a.ownerId === state.me.id))
  if (p === '/api/v1/apps' && m === 'POST') {
    const b = await body(req)
    const name = String(b.name ?? '')
    if (!/^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/.test(name)) return err(res, 400, 'Invalid name.')
    if (app(name)) return err(res, 409, `An app called ${name} already exists.`)
    const repo = state.repos.find((r) => r.id === Number(b.repoId))
    if (!repo) return err(res, 404, 'Repository not found.')
    if (!repo.allowed) return err(res, 403, 'This repository is not on the allowlist.')
    if (b.requireAuth && !fx.meta.authGating) return err(res, 503, 'Sign-in gating is not configured.')
    const a: App = {
      id: `a${Date.now()}`,
      name,
      url: `https://${name}.${fx.meta.baseDomain}`,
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
      cpu: (Number(b.cpu ?? 256) as App['cpu']) ?? 256,
      memoryMb: Number(b.memoryMb ?? 512),
      replicas: (Number(b.replicas ?? 1) as App['replicas']) ?? 1,
      hasDatabase: !!b.wantDatabase,
      hasCache: false,
      requireAuth: !!b.requireAuth,
      hasStorage: false,
      storageRetentionDays: 0,
      status: 'new',
      createdAt: now(),
      updatedAt: now(),
      latestDeployment: null,
    }
    state.apps.push(a)
    repo.appName = name
    state.env[name] = a.hasDatabase ? [{ key: 'DATABASE_URL', updatedBy: 'runway', updatedAt: now() }] : []
    state.runtimeLogs[name] = []
    log(state.me.email, 'app.created', name, { repo: repo.fullName })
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

    if (rest === '' && m === 'GET') return send(res, 200, a)
    if (rest === '' && m === 'PATCH') {
      const b = await body(req)
      const before = a.requireAuth
      Object.assign(a, b)
      a.updatedAt = now()
      log(state.me.email, 'app.updated', name, b)
      if ('requireAuth' in b && b.requireAuth !== before && a.latestDeployment && a.status === 'active') {
        startDeployment(a, { trigger: 'manual', by: state.me.email, image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: a.latestDeployment.commitMessage })
      }
      return send(res, 200, a)
    }
    if (rest === '' && m === 'DELETE') {
      a.status = 'deleting'
      log(state.me.email, 'app.deleted', name)
      setTimeout(() => {
        state.apps = state.apps.filter((x) => x.name !== name)
        const repo = state.repos.find((r) => r.appName === name)
        if (repo) repo.appName = null
      }, 4000)
      return send(res, 202)
    }
    if (rest === 'deploy' && m === 'POST') {
      if (a.latestDeployment && ['queued', 'building', 'deploying'].includes(a.latestDeployment.status)) return err(res, 409, 'A deployment is already in progress.')
      return send(res, 202, startDeployment(a, { trigger: 'manual', by: state.me.email, sha: fx.plan.headSha, message: fx.plan.headMessage }))
    }
    if (rest === 'deployments' && m === 'GET') return send(res, 200, state.deployments[name] ?? [])
    const dm = rest.match(/^deployments\/(\d+)(?:\/(rollback|logs))?$/)
    if (dm) {
      const d = (state.deployments[name] ?? []).find((x) => x.number === Number(dm[1]))
      if (!d) return err(res, 404, 'Deployment not found.')
      if (!dm[2]) return send(res, 200, d)
      if (dm[2] === 'logs') return send(res, 200, { lines: buildLogFor(d), nextSince: null })
      if (!d.imageUri) return err(res, 400, 'That deployment never built an image.')
      return send(res, 202, startDeployment(a, { trigger: 'rollback', by: state.me.email, image: d.imageUri, sha: d.commitSha, message: d.commitMessage }))
    }
    if (rest === 'logs') {
      const all = state.runtimeLogs[name] ?? []
      const since = url.searchParams.get('since')
      // Add a line now and then so "follow" has something to show.
      if (a.latestDeployment?.status === 'live' && Math.random() < 0.5) all.push({ ts: now(), message: ` GET / 200 in ${20 + Math.floor(Math.random() * 60)}ms` })
      const lines = since ? all.filter((l) => l.ts > since) : all.slice(-200)
      return send(res, 200, { lines, nextSince: all.length ? all[all.length - 1].ts : null })
    }
    if (rest === 'env' && m === 'GET') return send(res, 200, state.env[name] ?? [])
    if (rest === 'env' && m === 'PUT') {
      const b = await body(req)
      const vars = (b.vars ?? {}) as Record<string, string>
      const list = (state.env[name] ??= [])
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
      state.env[name] = (state.env[name] ?? []).filter((v) => v.key !== decodeURIComponent(em[1]))
      log(state.me.email, 'env.removed', name, { key: decodeURIComponent(em[1]) })
      return send(res, 204)
    }
    if (rest === 'database' && m === 'POST') {
      a.hasDatabase = true
      a.updatedAt = now()
      ;(state.env[name] ??= []).unshift({ key: 'DATABASE_URL', updatedBy: 'runway', updatedAt: now() })
      log(state.me.email, 'database.provisioned', name)
      if (a.latestDeployment) startDeployment(a, { trigger: 'manual', by: 'runway', image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: a.latestDeployment.commitMessage })
      return send(res, 200, { provisioned: true })
    }
    if (rest === 'storage' || rest === 'cache') {
      const b = m === 'POST' ? await body(req) : {}
      if (rest === 'cache') a.hasCache = m === 'POST'
      else {
        a.hasStorage = m === 'POST'
        a.storageRetentionDays = m === 'POST' ? Number(b.retentionDays ?? 90) : 0
        a.storageBucket = m === 'POST' ? `runway-sandbox-${name}-${a.id.slice(-6)}` : undefined
      }
      a.updatedAt = now()
      log(state.me.email, `${rest}.${m === 'POST' ? 'enabled' : 'disabled'}`, name, b)
      if (a.latestDeployment) startDeployment(a, { trigger: 'manual', by: 'runway', image: a.latestDeployment.imageUri, sha: a.latestDeployment.commitSha, message: a.latestDeployment.commitMessage })
      return send(res, 200, a)
    }
    if (rest === 'audit') return send(res, 200, state.audit.filter((e) => e.appName === name))
    return err(res, 404, 'Not found.')
  }

  // ---- admin
  if (state.me.role !== 'admin' && p.startsWith('/api/v1/admin/')) return err(res, 403, 'Admins only.')
  if (p === '/api/v1/admin/users') return send(res, 200, state.users)
  mm = p.match(/^\/api\/v1\/admin\/users\/(.+)$/)
  if (mm && m === 'PATCH') {
    const u = state.users.find((x) => x.id === decodeURIComponent(mm![1]))
    if (!u) return err(res, 404, 'User not found.')
    const b = await body(req)
    u.role = b.role as User['role']
    log(state.me.email, 'user.updated', null, { email: u.email, role: u.role })
    return send(res, 200, u)
  }
  if (p === '/api/v1/admin/audit') return send(res, 200, state.audit.slice(0, Number(url.searchParams.get('limit') ?? 200)))
  if (p === '/api/v1/admin/allowlist' && m === 'GET') return send(res, 200, state.allowlist)
  if (p === '/api/v1/admin/allowlist' && m === 'POST') {
    const b = await body(req)
    const pattern = String(b.pattern ?? '').trim()
    if (!pattern) return err(res, 400, 'Pattern is required.')
    state.allowlist = state.allowlist.filter((r) => r.pattern !== pattern)
    state.allowlist.unshift({ pattern, note: String(b.note ?? ''), addedBy: state.me.email, addedAt: now() })
    for (const r of state.repos) if (!r.allowed && matches(pattern, r)) r.allowed = true
    log(state.me.email, 'allowlist.added', null, { pattern })
    return send(res, 200, state.allowlist)
  }
  mm = p.match(/^\/api\/v1\/admin\/allowlist\/(.+)$/)
  if (mm && m === 'DELETE') {
    state.allowlist = state.allowlist.filter((r) => r.pattern !== decodeURIComponent(mm![1]))
    log(state.me.email, 'allowlist.removed', null, { pattern: decodeURIComponent(mm![1]) })
    return send(res, 204)
  }
  if (p === '/api/v1/mock/reset' && m === 'POST') {
    state = seed()
    return send(res, 204)
  }
  return err(res, 404, 'Not found.')
}

function matches(pattern: string, r: Repo): boolean {
  const re = new RegExp('^' + pattern.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*') + '$', 'i')
  return pattern.includes('/') ? re.test(r.fullName) : re.test(r.name)
}
