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
import type { AllowRequest, AllowRule, App, AuditEvent, CronJob, CronRun, Deployment, EnvVar, LogLine, Repo, ScanAllow, User } from '../src/api/types.ts'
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
  allowRequests: AllowRequest[]
  scanAllowlist: ScanAllow[]
  runtimeLogs: Record<string, LogLine[]>
  buildStarted: Record<string, number>
  objects: Record<string, MockObject[]>
  jobs: Record<string, CronJob[]>
  runs: Record<string, CronRun[]>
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
  // Give echo every add-on so the Database and Storage tabs are there to preview.
  apps[0].hasStorage = true
  apps[0].storageRetentionDays = 90
  apps[0].storageBucket = fx.storageBucket
  apps[0].hasCache = true
  return {
    signedIn: true,
    me: clone(fx.admin),
    users: clone(fx.users),
    repos: clone(fx.repos),
    apps,
    deployments: {
      echo: clone(fx.deployments.filter((d: Deployment) => d.number !== 15)),
      'sandbox-hello': [clone(fx.hello.latestDeployment!)],
      'sales-sync': [clone(fx.salesSync.latestDeployment!)],
    },
    env: { echo: clone(fx.envVars), 'sandbox-hello': [], 'sales-sync': [{ key: 'DATABASE_URL', updatedBy: 'runway', updatedAt: now() }] },
    audit: clone(fx.audit),
    allowlist: clone(fx.allowlist),
    allowRequests: clone(fx.allowRequests),
    scanAllowlist: clone(fx.scanAllowlist),
    runtimeLogs: { echo: clone(fx.runtimeLogs), 'sandbox-hello': [], 'sales-sync': [] },
    buildStarted: {},
    objects: { echo: fx.storageObjects.map((o) => ({ ...o, contentType: o.contentType ?? 'application/octet-stream' })) },
    jobs: { echo: clone(fx.jobs), 'sales-sync': [clone(fx.salesSync.job!)] },
    runs: { echo: clone(fx.jobRuns), 'sales-sync': clone(fx.salesSyncRuns) },
  }
}

let state = seed()
let nextAudit = 100
let mockSlack = true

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
    scanFindings: [],
    scanSummary: '',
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
      // Blocked by the scan, minus whatever an admin has allowed since.
      const allowed = new Set(state.scanAllowlist.map((r) => r.id))
      d.scanFindings = clone(fx.scanFindings).map((f) => ({ ...f, allowed: f.allowed || allowed.has(f.id) }))
      const blocking = d.scanFindings.filter((f) => !f.allowed)
      d.status = 'failed'
      d.buildStatus = 'failed'
      d.scanPassed = false
      d.scanSummary = blocking.length
        ? `The security scan blocked this build: ${blocking.length} finding${blocking.length === 1 ? '' : 's'} need a fix. Each one below says what to update.`
        : fx.scanFailedDeployment.scanSummary
      d.stackEvent = d.scanSummary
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
        if (!p.startsWith('/api/') && !p.startsWith('/auth/') && !p.startsWith('/__mock-s3/')) return next()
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
    // sandbox-invoices carries a runway.json in the mock, so the wizard's pre-fill can be seen.
    if (Number(mm[1]) === 103) return send(res, 200, { ...fx.plan, startCommand: 'npm start', notes: [...fx.plan.notes, 'runway.json found; its settings are filled in below.'], config: fx.runwayConfig })
    return send(res, 200, isStatic ? { ...fx.plan, framework: 'static', builder: 'static', buildCommand: '', startCommand: '', outputDir: 'public', notes: ['No package.json; serving files as they are.'], config: null } : fx.plan)
  }

  mm = p.match(/^\/api\/v1\/repos\/(\d+)\/request$/)
  if (mm && m === 'POST') {
    const repo = state.repos.find((r) => r.id === Number(mm![1]))
    if (!repo) return err(res, 404, 'Repository not found.')
    if (repo.allowed) return err(res, 409, 'this repository is already deployable')
    const b = await body(req)
    const note = String(b.note ?? '').trim()
    const existing = state.allowRequests.find((q) => q.repo === repo.fullName)
    if (existing) Object.assign(existing, { by: state.me.email, note: note || existing.note, at: now(), count: existing.count + 1 })
    else state.allowRequests.unshift({ repo: repo.fullName, by: state.me.email, note, at: now(), count: 1 })
    log(state.me.email, 'allowlist.request', null, { repo: repo.fullName, note })
    return send(res, 204)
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
    const kind: App['kind'] = b.kind === 'job' ? 'job' : 'web'
    // Sign-in is on unless an admin says otherwise.
    const requireAuth = kind === 'web' && fx.meta.authGating && (b.requireAuth === undefined || b.requireAuth === null ? true : !!b.requireAuth)
    if (kind === 'web' && fx.meta.authGating && !requireAuth && state.me.role !== 'admin')
      return err(res, 403, 'making an app reachable without signing in is an admin action; ask an admin to make it public under Settings → Sign-in')
    const sched = kind === 'job' ? describeSchedule(String(b.schedule ?? '')) : null
    if (kind === 'job' && !sched) return err(res, 400, 'invalid schedule: use "every 15 minutes", a five-field cron line like "0 9 * * 1-5", or rate(...) / cron(...)')
    const a: App = {
      id: `a${Date.now()}`,
      name,
      url: kind === 'job' ? '' : `https://${name}.${fx.meta.baseDomain}`,
      kind,
      managedByConfig: [],
      hasIcon: false,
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
      notify: true,
      hasDatabase: !!b.wantDatabase,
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
      state.jobs[name] = [run]
    }
    if (kind === 'web' && Array.isArray(b.jobs)) {
      state.jobs[name] = (b.jobs as { name: string; schedule: string; command: string; timeoutMinutes?: number }[]).map((j) => {
        const sched = describeSchedule(j.schedule) ?? { expr: j.schedule, text: j.schedule }
        return { name: j.name, schedule: j.schedule, scheduleExpression: sched.expr, scheduleText: sched.text, command: j.command, timeoutMinutes: j.timeoutMinutes ?? 60, enabled: true, createdBy: state.me.email, createdAt: now(), updatedAt: now() }
      })
    }
    state.apps.push(a)
    repo.appName = name
    state.env[name] = a.hasDatabase ? [{ key: 'DATABASE_URL', updatedBy: 'runway', updatedAt: now() }] : []
    state.runtimeLogs[name] = []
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

    if (rest === '' && m === 'GET') return send(res, 200, a)
    if (rest === '' && m === 'PATCH') {
      const b = await body(req)
      const before = a.requireAuth
      if ('requireAuth' in b && before && !b.requireAuth && state.me.role !== 'admin')
        return err(res, 403, 'making an app reachable without signing in is an admin action; ask an admin to make it public under Settings → Sign-in')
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
    const dm = rest.match(/^deployments\/(\d+)(?:\/(rollback|logs|cancel))?$/)
    if (dm) {
      const d = (state.deployments[name] ?? []).find((x) => x.number === Number(dm[1]))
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

    // ---- scheduled jobs
    if (rest === 'jobs' && m === 'GET') return send(res, 200, state.jobs[name] ?? [])
    if (rest === 'jobs/runs' && m === 'GET') return send(res, 200, (state.runs[name] ?? []).slice(0, Number(url.searchParams.get('limit') ?? 50)))
    if (rest === 'jobs' && m === 'POST') {
      const b = await body(req)
      const jobName = String(b.name ?? '').toLowerCase()
      if (!/^[a-z0-9][a-z0-9-]{0,19}$/.test(jobName)) return err(res, 400, 'invalid job: the name is lowercase letters, digits and dashes, up to 20 characters')
      const list = (state.jobs[name] ??= [])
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
      const list = state.jobs[name] ?? []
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
        state.jobs[name] = list.filter((j) => j.name !== jobName)
        log(state.me.email, 'job.delete', name, { job: jobName })
        return send(res, 204)
      }
      if (m === 'POST' && action === 'run') {
        if (!a.latestDeployment?.imageUri) return err(res, 400, 'that deployment never produced an image')
        const taskId = Array.from({ length: 32 }, () => '0123456789abcdef'[Math.floor(Math.random() * 16)]).join('')
        const run: CronRun = { taskId, job: job.name, trigger: 'manual', triggeredBy: state.me.email, status: 'running', exitCode: null, reason: '', startedAt: now(), stoppedAt: null }
        ;(state.runs[name] ??= []).unshift(run)
        state.runtimeLogs[name] ??= []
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
    if (rest === 'egress' && state.me.role !== 'admin') return err(res, 403, 'Admins only.')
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
      const objs = (state.objects[name] ??= [])
      const bucket = a.storageBucket ?? `runway-app-${name}-416417338600`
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
        return send(res, 200, { url: `/__mock-s3/${bucket}/${key.split('/').map(encodeURIComponent).join('/')}?app=${name}`, method, expiresAt: new Date(Date.now() + 120_000).toISOString() })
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
        state.objects[name] = objs.filter((o) => !keys.some((k) => o.key === k || (k.endsWith('/') && o.key.startsWith(k))))
        const deleted = before - state.objects[name].length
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

  // ---- admin
  if (state.me.role !== 'admin' && p.startsWith('/api/v1/admin/')) return err(res, 403, 'Admins only.')
  if (p === '/api/v1/admin/notifications' && m === 'GET') return send(res, 200, { slackConfigured: mockSlack })
  if (p === '/api/v1/admin/notifications/slack' && m === 'PUT') {
    const b = await body(req)
    const u = String(b.webhookUrl ?? '').trim()
    if (u && !u.startsWith('https://hooks.slack.com/')) return err(res, 400, 'that is not a Slack incoming webhook URL')
    mockSlack = !!u
    log(state.me.email, 'notifications.slack', null, { configured: mockSlack })
    return send(res, 200, { slackConfigured: mockSlack })
  }
  if (p === '/api/v1/admin/notifications/slack/test' && m === 'POST') return mockSlack ? send(res, 204) : err(res, 409, 'no Slack webhook is configured')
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
  if (p === '/api/v1/admin/allowlist/requests/dismiss' && m === 'POST') {
    const b = await body(req)
    state.allowRequests = state.allowRequests.filter((q) => q.repo !== String(b.repo ?? ''))
    log(state.me.email, 'allowlist.dismiss', null, { repo: b.repo })
    return send(res, 204)
  }
  if (p === '/api/v1/admin/allowlist/requests' && m === 'GET')
    return send(res, 200, state.allowRequests.filter((q) => !state.allowlist.some((r) => matches(r.pattern, { fullName: q.repo, name: q.repo.split('/')[1] ?? q.repo } as Repo))))
  if (p === '/api/v1/admin/scan-allowlist' && m === 'GET') return send(res, 200, state.scanAllowlist)
  if (p === '/api/v1/admin/scan-allowlist' && m === 'POST') {
    const b = await body(req)
    const id = String(b.id ?? '').trim()
    if (!/^(CVE-\d{4}-\d{4,}|GHSA-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4}|[A-Za-z0-9][A-Za-z0-9._:-]{2,63})$/.test(id))
      return err(res, 400, 'that does not look like a vulnerability id (expected CVE-YYYY-NNNN or GHSA-xxxx-xxxx-xxxx)')
    state.scanAllowlist = state.scanAllowlist.filter((r) => r.id !== id)
    state.scanAllowlist.unshift({ id, note: String(b.note ?? ''), addedBy: state.me.email, addedAt: now() })
    log(state.me.email, 'scan.allow', typeof b.appName === 'string' && b.appName ? b.appName : null, { id, note: b.note, ...(b.appName ? { app: b.appName, deployment: b.deployment } : {}) })
    return send(res, 200, state.scanAllowlist)
  }
  mm = p.match(/^\/api\/v1\/admin\/scan-allowlist\/(.+)$/)
  if (mm && m === 'DELETE') {
    const id = decodeURIComponent(mm[1])
    if (!state.scanAllowlist.some((r) => r.id === id)) return err(res, 404, 'not found')
    state.scanAllowlist = state.scanAllowlist.filter((r) => r.id !== id)
    log(state.me.email, 'scan.unallow', null, { id })
    return send(res, 204)
  }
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
  // View the mock as a plain member who owns every sample app (for
  // screenshots without admin-only chrome), or back as the admin.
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

function matches(pattern: string, r: Repo): boolean {
  const re = new RegExp('^' + pattern.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*') + '$', 'i')
  return pattern.includes('/') ? re.test(r.fullName) : re.test(r.name)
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
