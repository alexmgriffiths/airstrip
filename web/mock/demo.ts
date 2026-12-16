// The demo scene for `npm run dev:mock`: a fuller board than src/fixtures.ts
// (which stays small so stories read well), with one app in every state the
// UI can show. Everything here is made up: acme and side-projects workspaces,
// example.com people, *.airstrip.test addresses, a GitHub organisation that
// does not exist.
//
// Each app is in exactly one notable state so a walkthrough can point at it:
//
//   acme (you own it, and you are an operator)
//     echo           live container, Next.js, every add-on, custom domains   (fixtures)
//     hello          static site whose scan warned; its database is suspended (fixtures)
//     sales-sync     job app, runs nightly                                     (fixtures)
//     storefront     serverless Next.js on Reliable, 2 instances, own domain
//     docs           static Vite site, public (no sign-in)
//     api            Go container, building right now (goes live on a timer)
//     worker         Python container whose last rollout failed; #7 keeps serving
//     invoices       Node container kept off by the scan (a secret), so Deploy anyway shows
//     crawler        job app, paused, database suspended
//     chat           Nuxt app a deployment moved to a container: the banner
//     shop           Next.js container that could run serverless: the offer
//     legacy-portal  paused from Settings → Size (0 instances)
//     metrics        Go container at its Standard ceilings, database cooling down
//     status         static site with a domain still issuing its certificate
//   side-projects (you are a member; Jordan owns it)
//     blog           static Astro site
//     discord-bot    Node container

import type { App, AuditEvent, CronJob, CronRun, Deployment, DeploymentStatus, Domain, EnvVar, GitHubInstallation, LogLine, Repo } from '../src/api/types.ts'
import * as fx from '../src/fixtures.ts'

const minutesAgo = (m: number) => new Date(Date.now() - m * 60_000).toISOString()
const hoursAgo = (h: number) => minutesAgo(h * 60)
const daysAgo = (d: number) => minutesAgo(d * 24 * 60)
const GB = 1024 ** 3

/** A deterministic 40-hex commit sha from a label, so reloads show the same history. */
function shaFor(label: string): string {
  let h = 2166136261
  let out = ''
  for (let i = 0; out.length < 40; i++) {
    h ^= label.charCodeAt(i % label.length) + i
    h = Math.imul(h, 16777619) >>> 0
    out += h.toString(16).padStart(8, '0')
  }
  return out.slice(0, 40)
}

/** One deployment in an app's history; done ones carry an image or artifact. */
function dep(app: App, number: number, p: Partial<Deployment> & { status: DeploymentStatus }): Deployment {
  const done = p.status === 'live' || p.status === 'superseded'
  const sha = p.commitSha ?? shaFor(`${app.slug}#${number}`)
  const container = app.runtime === 'container'
  return {
    id: `${app.slug}-d${number}`,
    appId: app.id,
    number,
    commitSha: sha,
    commitMessage: `Deployment #${number}`,
    trigger: 'push',
    triggeredBy: 'github',
    buildStatus: done ? 'succeeded' : 'pending',
    rolloutStatus: done ? 'succeeded' : 'pending',
    imageUri: done && container ? `123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/${app.slug}@sha256:${sha.slice(0, 12)}…` : '',
    artifact: done && !container ? `s3://airstrip-builds-123456789012/${app.slug}/${sha.slice(0, 7)}/` : '',
    note: '',
    scanPassed: done ? true : null,
    scanFindings: [],
    scanSummary: '',
    scanBlocked: '',
    stackEvent: '',
    startedAt: hoursAgo(1),
    finishedAt: done ? minutesAgo(57) : null,
    ...p,
  }
}

/** A history, newest first; each entry's finishedAt is a few minutes after it started. */
function history(app: App, entries: (Partial<Deployment> & { number: number; status: DeploymentStatus; startedAt: string; minutes?: number })[]): Deployment[] {
  return entries.map(({ minutes = 3, ...e }) => {
    const done = e.status === 'live' || e.status === 'superseded' || e.status === 'failed'
    return dep(app, e.number, { finishedAt: done ? new Date(new Date(e.startedAt).getTime() + minutes * 60_000).toISOString() : null, ...e })
  })
}

const env = (keys: string[], by = 'alex@example.com', at = daysAgo(2)): EnvVar[] =>
  keys.map((key) => ({ key, updatedBy: key === 'DATABASE_URL' || key === 'REDIS_URL' ? fx.meta.platform : by, updatedAt: at }))

const lines = (entries: [number, string][]): LogLine[] => entries.map(([m, message]) => ({ ts: minutesAgo(m), message }))

// --- apps -------------------------------------------------------------------

const staticRuntimes = fx.docsSite.runtimes
const serverlessOk = fx.storefront.runtimes
const containerOnly = fx.echo.runtimes

export const storefront: App = {
  ...fx.storefront,
  id: 'a4', name: 'storefront', slug: 'storefront-9k2m', url: 'https://storefront-9k2m.airstrip.test',
  repoId: 106, repoFullName: 'acme/storefront',
  tier: 'reliable', limits: fx.reliableLimits, cpu: 512, memoryMb: 1024, replicas: 2,
  hasCache: true, hasDatabase: true, database: { ...fx.database, sizeBytes: Math.round(0.8 * GB) }, requireAuth: false,
  createdAt: daysAgo(20), updatedAt: hoursAgo(3), latestDeployment: null,
}

export const docs: App = {
  ...fx.docsSite,
  id: 'a5', name: 'docs', slug: 'docs-4h7p', url: 'https://docs-4h7p.airstrip.test',
  ownerId: 'u3', ownerEmail: 'priya@example.com', repoId: 107, repoFullName: 'acme/docs',
  requireAuth: false, createdAt: daysAgo(15), updatedAt: daysAgo(2), latestDeployment: null,
}

export const api: App = {
  ...fx.echo,
  id: 'a6', name: 'api', slug: 'api-6t2w', url: 'https://api-6t2w.airstrip.test',
  repoId: 108, repoFullName: 'acme/api', framework: 'go', builder: 'buildpacks', buildCommand: '', startCommand: '', port: 8080, healthPath: '/healthz',
  runtimeReason: 'A Go server runs as a container.', runtimes: containerOnly,
  hasDatabase: true, database: { ...fx.database, sizeBytes: Math.round(0.6 * GB) }, hasCache: true, hasStorage: false,
  managedByConfig: ['health check', 'cpu', 'memory'],
  createdAt: daysAgo(25), updatedAt: hoursAgo(5), latestDeployment: null,
}

export const worker: App = {
  ...fx.echo,
  id: 'a7', name: 'worker', slug: 'worker-3n8c', url: 'https://worker-3n8c.airstrip.test',
  repoId: 109, repoFullName: 'acme/worker', framework: 'python', buildCommand: '', startCommand: 'python -m worker', healthPath: '/health',
  runtimeReason: 'A Python server runs as a container.', runtimes: containerOnly,
  hasDatabase: true, database: { ...fx.database, sizeBytes: Math.round(0.2 * GB) }, hasCache: true, hasStorage: true, storageRetentionDays: 30, storageBucket: 'airstrip-app-worker-3n8c-123456789012',
  requireAuth: false, createdAt: daysAgo(11), updatedAt: minutesAgo(40), latestDeployment: null,
}

export const invoices: App = {
  ...fx.echo,
  id: 'a8', name: 'invoices', slug: 'invoices-9e2f', url: 'https://invoices-9e2f.airstrip.test',
  ownerId: 'u2', ownerEmail: 'sam@example.com', repoId: 110, repoFullName: 'acme/invoices-service', framework: 'express', startCommand: 'node server.js',
  runtimeReason: 'An Express server runs as a container.', runtimes: containerOnly,
  hasDatabase: true, database: { ...fx.databaseReadOnly }, hasStorage: true, storageRetentionDays: 365, storageBucket: 'airstrip-app-invoices-9e2f-123456789012',
  createdAt: daysAgo(40), updatedAt: hoursAgo(2), latestDeployment: null,
}

export const crawler: App = {
  ...fx.salesSync,
  id: 'a9', name: 'crawler', slug: 'crawler-4d8a', ownerId: 'u2', ownerEmail: 'sam@example.com',
  repoId: 111, repoFullName: 'acme/crawler', startCommand: 'python crawl.py --all',
  database: { ...fx.databaseSuspended, sizeBytes: Math.round(0.4 * GB) },
  job: {
    name: 'run', schedule: 'every 6 hours', scheduleExpression: 'rate(6 hours)', scheduleText: 'every 6 hours',
    command: 'python crawl.py --all', timeoutMinutes: 120, enabled: false, createdBy: 'sam@example.com', createdAt: daysAgo(18), updatedAt: hoursAgo(7),
  },
  createdAt: daysAgo(18), updatedAt: hoursAgo(7), latestDeployment: null,
}

export const chat: App = {
  ...fx.echoMoved,
  id: 'a10', name: 'chat', slug: 'chat-5r9v', url: 'https://chat-5r9v.airstrip.test',
  repoId: 112, repoFullName: 'acme/chat', framework: 'nuxt', startCommand: 'node .output/server/index.mjs',
  detectedRuntime: 'serverless', runtimeReason: 'Nuxt deploys serverless through Nitro, but this app keeps websockets open, so it runs as a container.',
  runtimes: serverlessOk,
  runtimeNotice: 'This app now runs as a container. Deployment #9 found that socket.io needs a server that stays up (websockets), so this app runs as a container. Same address; billed by the hour from now on.',
  runtimeNoticeAt: hoursAgo(1),
  hasDatabase: false, database: undefined, hasCache: true, hasStorage: false,
  createdAt: daysAgo(8), updatedAt: hoursAgo(1), latestDeployment: null,
}

export const shop: App = {
  ...fx.echoCouldBeServerless,
  id: 'a11', name: 'shop', slug: 'shop-1a2b', url: 'https://shop-1a2b.airstrip.test',
  ownerId: 'u3', ownerEmail: 'priya@example.com', repoId: 113, repoFullName: 'acme/shop',
  runtimeReason: 'Chosen when the app was created; Next.js could also run serverless.',
  requireAuth: true, createdAt: daysAgo(4), updatedAt: hoursAgo(9), latestDeployment: null,
}

export const legacyPortal: App = {
  ...fx.echoPaused,
  id: 'a12', name: 'legacy-portal', slug: 'legacy-portal-8m4x', url: 'https://legacy-portal-8m4x.airstrip.test',
  repoId: 114, repoFullName: 'acme/legacy-portal', framework: 'ruby', buildCommand: 'bundle exec rake assets:precompile', startCommand: 'bundle exec puma -C config/puma.rb', port: 3000,
  runtimeReason: 'A Rails server runs as a container.', runtimes: containerOnly,
  hasDatabase: true, database: { ...fx.database, sizeBytes: Math.round(1.9 * GB) }, hasStorage: false, hasCache: false,
  createdAt: daysAgo(60), updatedAt: daysAgo(3), latestDeployment: null,
}

export const metrics: App = {
  ...fx.echoAtCeiling,
  id: 'a13', name: 'metrics', slug: 'metrics-2q6z', url: 'https://metrics-2q6z.airstrip.test',
  repoId: 115, repoFullName: 'acme/metrics', framework: 'go', buildCommand: '', startCommand: '', healthPath: '/ready',
  runtimeReason: 'A Go server runs as a container.', runtimes: containerOnly,
  hasDatabase: true, database: { ...fx.databaseCooldown, sizeBytes: Math.round(1.5 * GB) }, hasCache: false, hasStorage: false,
  createdAt: daysAgo(30), updatedAt: minutesAgo(35), latestDeployment: null,
}

export const status: App = {
  ...fx.docsSite,
  id: 'a14', name: 'status', slug: 'status-7w3e', url: 'https://status-7w3e.airstrip.test', framework: 'astro', buildCommand: 'npm run build', outputDir: 'dist', staticMode: 'pages',
  runtimeReason: 'Astro builds static files; nothing runs.', runtimes: staticRuntimes,
  repoId: 116, repoFullName: 'acme/status', requireAuth: false,
  createdAt: daysAgo(1), updatedAt: minutesAgo(20), latestDeployment: null,
}

export const blog: App = {
  ...fx.docsSite,
  id: 'a15', name: 'blog', slug: 'blog-6k1r', url: 'https://blog-6k1r.airstrip.test', workspaceId: 'w2', framework: 'astro', buildCommand: 'npm run build', outputDir: 'dist', staticMode: 'pages',
  runtimeReason: 'Astro builds static files; nothing runs.', runtimes: staticRuntimes,
  ownerId: 'u4', ownerEmail: 'jordan@example.com', repoId: 201, repoFullName: 'jlee/blog', requireAuth: false,
  createdAt: daysAgo(12), updatedAt: daysAgo(1), latestDeployment: null,
}

export const discordBot: App = {
  ...fx.echo,
  id: 'a16', name: 'discord-bot', slug: 'discord-bot-3p7y', url: 'https://discord-bot-3p7y.airstrip.test', workspaceId: 'w2', framework: 'node', buildCommand: '', startCommand: 'node bot.js', healthPath: '/',
  runtimeReason: 'A Node server runs as a container.', runtimes: containerOnly,
  ownerId: 'u4', ownerEmail: 'jordan@example.com', repoId: 202, repoFullName: 'jlee/discord-bot',
  hasDatabase: false, database: undefined, hasCache: false, hasStorage: false, requireAuth: false,
  createdAt: daysAgo(10), updatedAt: daysAgo(4), latestDeployment: null,
}

export const apps: App[] = [storefront, docs, api, worker, invoices, crawler, chat, shop, legacyPortal, metrics, status, blog, discordBot]

// --- deployments --------------------------------------------------------------

export const deployments: Record<string, Deployment[]> = {
  [storefront.slug]: history(storefront, [
    { number: 23, status: 'live', commitMessage: 'Add gift cards to checkout', startedAt: hoursAgo(3), minutes: 4 },
    { number: 22, status: 'superseded', commitMessage: 'Bump next to 15.5', startedAt: daysAgo(1), minutes: 5 },
    { number: 21, status: 'superseded', commitMessage: 'Fix cart total rounding', trigger: 'manual', triggeredBy: 'alex@example.com', startedAt: daysAgo(3) },
    { number: 20, status: 'superseded', commitMessage: 'Serverless: move image optimisation to the edge', startedAt: daysAgo(6), minutes: 6 },
  ]),
  [docs.slug]: history(docs, [
    { number: 6, status: 'live', commitMessage: 'Document the storage add-on', triggeredBy: 'github', startedAt: daysAgo(2), minutes: 1 },
    { number: 5, status: 'superseded', commitMessage: 'Fix broken anchor links', startedAt: daysAgo(5), minutes: 1 },
    { number: 4, status: 'superseded', commitMessage: 'Add the scheduled jobs guide', startedAt: daysAgo(9), minutes: 2 },
  ]),
  // #18 is started on a timer when the mock boots (see seedInProgress in api.ts); this is what came before.
  [api.slug]: history(api, [
    { number: 17, status: 'live', commitMessage: 'Paginate /v1/orders', startedAt: hoursAgo(5), minutes: 3 },
    { number: 16, status: 'superseded', commitMessage: 'Cache product lookups in Redis', startedAt: daysAgo(1), minutes: 3 },
    {
      number: 15, status: 'failed', commitMessage: 'Tighten the readiness probe', buildStatus: 'succeeded', rolloutStatus: 'failed', scanPassed: true,
      imageUri: `123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/${api.slug}@sha256:4c1e9a7b2d3f…`,
      stackEvent: 'Resource handler returned message: "Circuit breaker triggered: task failed health checks"', startedAt: daysAgo(2), minutes: 9,
    },
    { number: 14, status: 'superseded', commitMessage: 'Add /healthz', startedAt: daysAgo(3) },
  ]),
  [worker.slug]: history(worker, [
    {
      number: 8, status: 'failed', commitMessage: 'Move to Python 3.13', buildStatus: 'succeeded', rolloutStatus: 'failed', scanPassed: true,
      imageUri: `123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/${worker.slug}@sha256:b7e2c0d9f1a3…`,
      stackEvent: 'Resource handler returned message: "Circuit breaker triggered: task failed health checks"; rolled back, #7 keeps serving',
      startedAt: minutesAgo(40), minutes: 11,
    },
    { number: 7, status: 'live', commitMessage: 'Retry failed webhooks with backoff', startedAt: daysAgo(1), minutes: 4 },
    { number: 6, status: 'superseded', commitMessage: 'Write results to storage', startedAt: daysAgo(4), minutes: 4 },
    { number: 5, status: 'superseded', commitMessage: 'Add the Redis queue', trigger: 'manual', triggeredBy: 'alex@example.com', startedAt: daysAgo(7), minutes: 5 },
  ]),
  [invoices.slug]: history(invoices, [
    {
      number: 31, status: 'failed', commitMessage: 'Add the Stripe reconciliation script', trigger: 'push', buildStatus: 'failed', rolloutStatus: 'skipped',
      scanPassed: false, scanFindings: fx.scanFindings, scanBlocked: 'secrets',
      scanSummary: "The security scan kept this build off: 1 secret in the app's files, which this workspace blocks. It also reported 2 known vulnerabilities in the app's dependencies with a fix available. Each one below says what to update.",
      stackEvent: "The security scan kept this build off: 1 secret in the app's files, which this workspace blocks.",
      startedAt: hoursAgo(2), minutes: 4,
    },
    { number: 30, status: 'live', commitMessage: 'PDF invoices: embed the fonts', triggeredBy: 'github', startedAt: daysAgo(2), minutes: 5 },
    { number: 29, status: 'superseded', commitMessage: 'Rollback: restore the old tax table', trigger: 'rollback', triggeredBy: 'sam@example.com', startedAt: daysAgo(5), minutes: 2 },
    { number: 28, status: 'superseded', commitMessage: 'New tax table for 2027', startedAt: daysAgo(5), minutes: 5 },
    { number: 27, status: 'superseded', commitMessage: 'Export invoices to storage nightly', startedAt: daysAgo(12), minutes: 5 },
  ]),
  [crawler.slug]: history(crawler, [
    { number: 12, status: 'live', commitMessage: 'Pause the schedule while the database recovers', trigger: 'manual', triggeredBy: 'sam@example.com', startedAt: hoursAgo(7), minutes: 2 },
    { number: 11, status: 'superseded', commitMessage: 'Crawl sitemaps in parallel', startedAt: daysAgo(2), minutes: 3 },
    { number: 10, status: 'superseded', commitMessage: 'Respect robots.txt crawl-delay', startedAt: daysAgo(6), minutes: 3 },
  ]),
  [chat.slug]: history(chat, [
    {
      number: 9, status: 'live', commitMessage: 'Presence: show who is typing', startedAt: hoursAgo(1), minutes: 6,
      note: 'Moved to a container: socket.io needs a server that stays up (websockets).',
    },
    { number: 8, status: 'superseded', commitMessage: 'Message reactions', artifact: `s3://airstrip-builds-123456789012/${chat.slug}/d4e5f6a/`, imageUri: '', startedAt: daysAgo(2), minutes: 3 },
    { number: 7, status: 'superseded', commitMessage: 'Initial Nuxt app', artifact: `s3://airstrip-builds-123456789012/${chat.slug}/a1b2c3d/`, imageUri: '', startedAt: daysAgo(8), minutes: 3 },
  ]),
  [shop.slug]: history(shop, [
    { number: 3, status: 'live', commitMessage: 'Product search', startedAt: hoursAgo(9), minutes: 4 },
    { number: 2, status: 'superseded', commitMessage: 'Checkout with Stripe', startedAt: daysAgo(2), minutes: 4 },
    { number: 1, status: 'superseded', commitMessage: 'Initial commit', startedAt: daysAgo(4), minutes: 5 },
  ]),
  [legacyPortal.slug]: history(legacyPortal, [
    { number: 42, status: 'live', commitMessage: 'Redirect everyone to the new portal', startedAt: daysAgo(3), minutes: 7 },
    { number: 41, status: 'superseded', commitMessage: 'Security patch: rails 7.1.5.1', startedAt: daysAgo(20), minutes: 8 },
    { number: 40, status: 'superseded', commitMessage: 'Bump ruby to 3.3', startedAt: daysAgo(45), minutes: 9 },
  ]),
  [metrics.slug]: history(metrics, [
    { number: 27, status: 'live', commitMessage: 'Batch inserts for the ingest endpoint', startedAt: minutesAgo(35), minutes: 3 },
    { number: 26, status: 'superseded', commitMessage: 'Raise CPU and memory to the Standard ceiling', trigger: 'manual', triggeredBy: 'alex@example.com', startedAt: hoursAgo(6), minutes: 3 },
    { number: 25, status: 'superseded', commitMessage: 'Retention: drop samples older than 30 days', startedAt: daysAgo(1), minutes: 3 },
  ]),
  [status.slug]: history(status, [
    { number: 2, status: 'live', commitMessage: 'Add the incident history page', startedAt: minutesAgo(20), minutes: 1 },
    { number: 1, status: 'superseded', commitMessage: 'Initial commit', startedAt: daysAgo(1), minutes: 1 },
  ]),
  [blog.slug]: history(blog, [
    { number: 9, status: 'live', commitMessage: 'Post: what I learned shipping a side project', triggeredBy: 'github', startedAt: daysAgo(1), minutes: 1 },
    { number: 8, status: 'superseded', commitMessage: 'Dark mode', startedAt: daysAgo(5), minutes: 1 },
  ]),
  [discordBot.slug]: history(discordBot, [
    { number: 5, status: 'live', commitMessage: 'Add /remind command', startedAt: daysAgo(4), minutes: 3 },
    { number: 4, status: 'superseded', commitMessage: 'Reconnect on gateway resume', startedAt: daysAgo(8), minutes: 3 },
  ]),
}

/** What the mock starts on a timer when it boots, so one app is mid-deploy when the page opens. */
export const inProgress = { app: api.name, sha: shaFor(`${api.slug}#18`), message: 'Rate-limit the public endpoints' }

// --- per-app records ----------------------------------------------------------

export const envVars: Record<string, EnvVar[]> = {
  [storefront.slug]: env(['DATABASE_URL', 'NEXT_PUBLIC_SITE_URL', 'REDIS_URL', 'STRIPE_SECRET_KEY', 'STRIPE_WEBHOOK_SECRET']),
  [docs.slug]: [],
  [api.slug]: env(['DATABASE_URL', 'JWT_SIGNING_KEY', 'LOG_LEVEL', 'REDIS_URL', 'SENTRY_DSN']),
  [worker.slug]: env(['DATABASE_URL', 'OPENAI_API_KEY', 'REDIS_URL', 'SLACK_WEBHOOK_URL'], 'alex@example.com', daysAgo(7)),
  [invoices.slug]: env(['DATABASE_URL', 'PDF_FONT_DIR', 'STRIPE_SECRET_KEY'], 'sam@example.com', daysAgo(12)),
  [crawler.slug]: env(['DATABASE_URL', 'USER_AGENT'], 'sam@example.com', daysAgo(18)),
  [chat.slug]: env(['NUXT_SESSION_PASSWORD', 'REDIS_URL'], 'alex@example.com', daysAgo(8)),
  [shop.slug]: env(['NEXTAUTH_SECRET', 'STRIPE_PUBLISHABLE_KEY', 'STRIPE_SECRET_KEY'], 'priya@example.com', daysAgo(4)),
  [legacyPortal.slug]: env(['DATABASE_URL', 'RAILS_MASTER_KEY', 'SECRET_KEY_BASE'], 'alex@example.com', daysAgo(60)),
  [metrics.slug]: env(['DATABASE_URL', 'INGEST_TOKEN'], 'alex@example.com', daysAgo(30)),
  [status.slug]: [],
  [blog.slug]: [],
  [discordBot.slug]: env(['DISCORD_TOKEN', 'GUILD_ID'], 'jordan@example.com', daysAgo(10)),
}

export const runtimeLogs: Record<string, LogLine[]> = {
  [storefront.slug]: lines([
    [180, '  ▲ Next.js 15.5.0 (serverless)'],
    [180, ' ✓ Ready in 1.2s'],
    [44, ' GET / 200 in 61ms'],
    [43, ' GET /products/gift-card 200 in 88ms'],
    [31, ' POST /api/checkout 200 in 412ms'],
    [12, ' GET /cart 200 in 37ms'],
    [3, ' POST /api/checkout 200 in 388ms'],
  ]),
  [docs.slug]: [],
  [api.slug]: lines([
    [300, '{"level":"info","msg":"listening","addr":":8080","version":"17"}'],
    [300, '{"level":"info","msg":"connected","db":"postgres","pool":10}'],
    [48, '{"level":"info","msg":"request","method":"GET","path":"/v1/orders","status":200,"ms":23}'],
    [47, '{"level":"info","msg":"request","method":"POST","path":"/v1/orders","status":201,"ms":64}'],
    [20, '{"level":"warn","msg":"cache miss","key":"product:8812"}'],
    [6, '{"level":"info","msg":"request","method":"GET","path":"/v1/orders?page=3","status":200,"ms":31}'],
  ]),
  [worker.slug]: lines([
    [1500, 'INFO worker: started 4 consumers on queue "webhooks"'],
    [95, 'INFO worker: delivered webhook 7f3a (attempt 1) in 212ms'],
    [71, 'WARNING worker: webhook 7f3c failed (502 Bad Gateway); retrying in 30s'],
    [70, 'INFO worker: delivered webhook 7f3c (attempt 2) in 198ms'],
    [41, 'INFO worker: wrote results/2026-10-10.jsonl to storage (38 KB)'],
    [39, 'Traceback (most recent call last):'],
    [39, '  File "/workspace/worker/__main__.py", line 12, in <module>'],
    [39, 'ModuleNotFoundError: No module named "imp"'],
    [38, 'ECS: task stopped (exit 1); health check failed 3 times'],
  ]),
  [invoices.slug]: lines([
    [2880, '> invoices@2.4.0 start'],
    [2880, 'Server listening on :8080'],
    [120, 'POST /invoices/inv_2211/pdf 200 1203ms'],
    [52, 'GET /invoices?customer=cus_88 200 44ms'],
    [9, 'POST /invoices/inv_2214/pdf 200 1188ms'],
  ]),
  [crawler.slug]: lines([
    [420, 'crawler: starting run 7c2e; 1,204 sitemaps queued'],
    [419, 'psycopg.OperationalError: connection refused: database is suspended'],
    [419, 'crawler: giving up after 3 attempts'],
  ]),
  [chat.slug]: lines([
    [60, 'Listening on http://[::]:8080'],
    [60, '[socket.io] server attached'],
    [22, '[socket.io] client connected (sid 8Xk2…): 14 online'],
    [8, '[socket.io] client connected (sid pQ1m…): 15 online'],
  ]),
  [shop.slug]: lines([
    [540, '  ▲ Next.js 15.4.2'],
    [540, ' ✓ Ready in 744ms'],
    [30, ' GET /search?q=lamp 200 in 92ms'],
    [4, ' GET /products/lamp-01 200 in 48ms'],
  ]),
  [legacyPortal.slug]: lines([
    [4320, 'Puma starting in cluster mode...'],
    [4320, '* Listening on http://0.0.0.0:3000'],
    [4318, 'Stopping: 0 instances requested from Settings → Size'],
  ]),
  [metrics.slug]: lines([
    [35, '{"level":"info","msg":"listening","addr":":8080"}'],
    [26, '{"level":"warn","msg":"pool exhausted","waiting":14,"max":10}'],
    [25, '{"level":"error","msg":"insert batch","err":"FATAL: too many connections for role \\"metrics\\""}'],
    [24, '{"level":"warn","msg":"database cooling down","until":"+60m"}'],
    [2, '{"level":"info","msg":"ingest","samples":1200,"ms":48}'],
  ]),
  [status.slug]: [],
  [blog.slug]: [],
  [discordBot.slug]: lines([
    [5760, 'Logged in as acme-bot#4421'],
    [16, '/remind: scheduled for jordan in 2h'],
  ]),
}

export const jobs: Record<string, CronJob[]> = {
  [storefront.slug]: [
    { name: 'sitemap', schedule: '0 4 * * *', scheduleExpression: 'cron(0 4 * * ? *)', scheduleText: 'every day at 04:00 UTC', command: 'npm run sitemap', timeoutMinutes: 15, enabled: true, createdBy: 'alex@example.com', createdAt: daysAgo(14), updatedAt: daysAgo(14) },
  ],
  [api.slug]: [
    { name: 'cleanup', schedule: 'every hour', scheduleExpression: 'rate(1 hour)', scheduleText: 'every hour', command: './api cleanup --older-than 24h', timeoutMinutes: 10, enabled: true, createdBy: 'alex@example.com', createdAt: daysAgo(20), updatedAt: daysAgo(20) },
    { name: 'reindex', schedule: '0 3 * * 0', scheduleExpression: 'cron(0 3 ? * SUN *)', scheduleText: 'every Sunday at 03:00 UTC', command: './api reindex', timeoutMinutes: 60, enabled: true, createdBy: 'alex@example.com', createdAt: daysAgo(10), updatedAt: daysAgo(10) },
  ],
  [invoices.slug]: [
    { name: 'export', schedule: '30 1 * * *', scheduleExpression: 'cron(30 1 * * ? *)', scheduleText: 'every day at 01:30 UTC', command: 'node scripts/export.js', timeoutMinutes: 30, enabled: true, createdBy: 'sam@example.com', createdAt: daysAgo(12), updatedAt: daysAgo(12) },
  ],
  [crawler.slug]: [crawler.job!],
}

const run = (job: string, p: Partial<CronRun> & { status: CronRun['status']; startedAt: string; minutes?: number }): CronRun => {
  const { minutes = 2, ...rest } = p
  const started = new Date(p.startedAt).getTime()
  return {
    taskId: shaFor(`${job}${p.startedAt}`).slice(0, 32), job, trigger: 'schedule', triggeredBy: 'scheduler',
    exitCode: p.status === 'succeeded' ? 0 : p.status === 'failed' ? 1 : null, reason: '',
    stoppedAt: p.status === 'running' ? null : new Date(started + minutes * 60_000).toISOString(),
    ...rest,
  }
}

export const runs: Record<string, CronRun[]> = {
  [storefront.slug]: [
    run('sitemap', { status: 'succeeded', startedAt: hoursAgo(15), minutes: 1 }),
    run('sitemap', { status: 'succeeded', startedAt: hoursAgo(39), minutes: 1 }),
    run('sitemap', { status: 'succeeded', startedAt: hoursAgo(63), minutes: 1 }),
  ],
  [api.slug]: [
    run('cleanup', { status: 'running', startedAt: minutesAgo(1) }),
    run('cleanup', { status: 'succeeded', startedAt: minutesAgo(61), minutes: 1 }),
    run('cleanup', { status: 'succeeded', startedAt: minutesAgo(121), minutes: 1 }),
    run('reindex', { status: 'timed_out', startedAt: daysAgo(3), minutes: 60, reason: `${fx.meta.platform}: exceeded the job's 60-minute limit` }),
    run('cleanup', { status: 'succeeded', startedAt: minutesAgo(181), minutes: 1 }),
    run('reindex', { status: 'succeeded', startedAt: daysAgo(10), minutes: 41 }),
  ],
  [invoices.slug]: [
    run('export', { status: 'succeeded', startedAt: hoursAgo(17), minutes: 4 }),
    run('export', { status: 'failed', startedAt: hoursAgo(41), minutes: 1, reason: 'exited with code 1' }),
    run('export', { status: 'succeeded', startedAt: hoursAgo(65), minutes: 4 }),
  ],
  [crawler.slug]: [
    run('run', { status: 'failed', startedAt: hoursAgo(7), minutes: 1, reason: 'exited with code 1' }),
    run('run', { status: 'failed', startedAt: hoursAgo(13), minutes: 1, reason: 'exited with code 1' }),
    run('run', { status: 'stopped', trigger: 'manual', triggeredBy: 'sam@example.com', startedAt: hoursAgo(19), minutes: 48, reason: 'stopped by sam@example.com' }),
    run('run', { status: 'timed_out', startedAt: hoursAgo(25), minutes: 120, reason: `${fx.meta.platform}: exceeded the job's 120-minute limit` }),
    run('run', { status: 'succeeded', startedAt: hoursAgo(31), minutes: 73 }),
    run('run', { status: 'succeeded', startedAt: hoursAgo(37), minutes: 70 }),
  ],
}

export const domains: Record<string, Domain[]> = {
  [storefront.slug]: [
    {
      domain: 'shop.acme.com', status: 'active',
      records: [
        { type: 'CNAME', name: 'shop.acme.com', value: `${storefront.slug}.airstrip.test`, purpose: 'route' },
        { type: 'CNAME', name: '_4f2a1c.shop.acme.com', value: '_c1a2f4.acm-validations.aws', purpose: 'certificate' },
      ],
      message: '', createdAt: daysAgo(18), activatedAt: daysAgo(17),
    },
  ],
  [status.slug]: [
    {
      domain: 'status.acme.com', status: 'issuing',
      records: [
        { type: 'CNAME', name: 'status.acme.com', value: `${status.slug}.airstrip.test`, purpose: 'route' },
        { type: 'CNAME', name: '_9b2f4a.status.acme.com', value: '_e51c8d.acm-validations.aws', purpose: 'certificate' },
      ],
      message: 'Records found. Requesting the certificate; this usually takes a few minutes.', createdAt: minutesAgo(18), activatedAt: null,
    },
  ],
  [blog.slug]: [
    {
      domain: 'jordanlee.dev', status: 'active',
      records: [
        { type: 'CNAME', name: 'jordanlee.dev', value: `${blog.slug}.airstrip.test`, purpose: 'route' },
        { type: 'CNAME', name: '_7d8e9f.jordanlee.dev', value: '_f9e8d7.acm-validations.aws', purpose: 'certificate' },
      ],
      message: '', createdAt: daysAgo(11), activatedAt: daysAgo(11),
    },
  ],
}

// --- repositories and installations ----------------------------------------

export const repos: Repo[] = [
  { id: 106, fullName: 'acme/storefront', name: 'storefront', private: true, defaultBranch: 'main', pushedAt: hoursAgo(3), appName: 'storefront', installationId: 5011 },
  { id: 107, fullName: 'acme/docs', name: 'docs', private: false, defaultBranch: 'main', pushedAt: daysAgo(2), appName: 'docs', installationId: 5011 },
  { id: 108, fullName: 'acme/api', name: 'api', private: true, defaultBranch: 'main', pushedAt: minutesAgo(1), appName: 'api', installationId: 5011 },
  { id: 109, fullName: 'acme/worker', name: 'worker', private: true, defaultBranch: 'main', pushedAt: minutesAgo(40), appName: 'worker', installationId: 5011 },
  { id: 110, fullName: 'acme/invoices-service', name: 'invoices-service', private: true, defaultBranch: 'main', pushedAt: hoursAgo(2), appName: 'invoices', installationId: 5011 },
  { id: 111, fullName: 'acme/crawler', name: 'crawler', private: true, defaultBranch: 'main', pushedAt: hoursAgo(7), appName: 'crawler', installationId: 5011 },
  { id: 112, fullName: 'acme/chat', name: 'chat', private: true, defaultBranch: 'main', pushedAt: hoursAgo(1), appName: 'chat', installationId: 5011 },
  { id: 113, fullName: 'acme/shop', name: 'shop', private: true, defaultBranch: 'main', pushedAt: hoursAgo(9), appName: 'shop', installationId: 5011 },
  { id: 114, fullName: 'acme/legacy-portal', name: 'legacy-portal', private: true, defaultBranch: 'master', pushedAt: daysAgo(3), appName: 'legacy-portal', installationId: 5011 },
  { id: 115, fullName: 'acme/metrics', name: 'metrics', private: true, defaultBranch: 'main', pushedAt: minutesAgo(35), appName: 'metrics', installationId: 5011 },
  { id: 116, fullName: 'acme/status', name: 'status', private: false, defaultBranch: 'main', pushedAt: minutesAgo(20), appName: 'status', installationId: 5011 },
  { id: 117, fullName: 'acme/mobile-api', name: 'mobile-api', private: true, defaultBranch: 'main', pushedAt: hoursAgo(6), appName: null, installationId: 5011 },
  { id: 118, fullName: 'acme/newsletter', name: 'newsletter', private: true, defaultBranch: 'main', pushedAt: daysAgo(1), appName: null, installationId: 5011 },
  { id: 201, fullName: 'jlee/blog', name: 'blog', private: false, defaultBranch: 'main', pushedAt: daysAgo(1), appName: 'blog', installationId: 5014 },
  { id: 202, fullName: 'jlee/discord-bot', name: 'discord-bot', private: true, defaultBranch: 'main', pushedAt: daysAgo(4), appName: 'discord-bot', installationId: 5014 },
  { id: 203, fullName: 'jlee/dotfiles', name: 'dotfiles', private: false, defaultBranch: 'main', pushedAt: daysAgo(9), appName: null, installationId: 5014 },
]

/** side-projects deploys through Jordan's own installation. */
export const sideProjectsInstallations: GitHubInstallation[] = [{ id: 5014, account: 'jlee', accountType: 'User', repos: 3, installedAt: daysAgo(12), suspended: false }]

// --- audit --------------------------------------------------------------------

/** Workspace activity across the demo apps, newest first; ids start where the fixtures leave off. */
export const audit: (AuditEvent & { workspaceId: string })[] = (
  [
    [minutesAgo(18), 'alex@example.com', 'domain.add', 'status', { domain: 'status.acme.com' }, 'w1'],
    [minutesAgo(20), 'github', 'deployment.live', 'status', { number: 2 }, 'w1'],
    [minutesAgo(24), fx.meta.platform, 'database.cooldown', 'metrics', { until: '+60m' }, 'w1'],
    [minutesAgo(29), 'github', 'deployment.failed', 'worker', { number: 8, reason: 'rollout' }, 'w1'],
    [minutesAgo(35), 'github', 'deployment.live', 'metrics', { number: 27 }, 'w1'],
    [hoursAgo(1), 'github', 'deployment.live', 'chat', { number: 9, runtime: 'container', reason: 'websockets' }, 'w1'],
    [hoursAgo(2), 'github', 'deployment.failed', 'invoices', { number: 31, reason: 'scan', blocked: 'secrets' }, 'w1'],
    [hoursAgo(3), 'github', 'deployment.live', 'storefront', { number: 23 }, 'w1'],
    [hoursAgo(5), 'github', 'deployment.live', 'api', { number: 17 }, 'w1'],
    [hoursAgo(7), 'sam@example.com', 'job.update', 'crawler', { job: 'run', enabled: false }, 'w1'],
    [hoursAgo(7), fx.meta.platform, 'database.suspend', 'crawler', {}, 'w1'],
    [hoursAgo(9), 'github', 'deployment.live', 'shop', { number: 3 }, 'w1'],
    [daysAgo(1), 'github', 'deployment.live', 'blog', { number: 9 }, 'w2'],
    [daysAgo(1), 'alex@example.com', 'workspace.invite', null, { email: 'jordan@example.com', role: 'member' }, 'w1'],
    [daysAgo(2), 'priya@example.com', 'app.updated', 'docs', { requireAuth: false }, 'w1'],
    [daysAgo(3), 'alex@example.com', 'app.updated', 'legacy-portal', { replicas: 0 }, 'w1'],
    [daysAgo(4), 'priya@example.com', 'app.created', 'shop', { repo: 'acme/shop' }, 'w1'],
    [daysAgo(4), 'jordan@example.com', 'deployment.live', 'discord-bot', { number: 5 }, 'w2'],
    [daysAgo(5), 'sam@example.com', 'deployment.rollback', 'invoices', { number: 29, from: 28 }, 'w1'],
    [daysAgo(7), 'alex@example.com', 'env.set', 'worker', { keys: ['OPENAI_API_KEY', 'SLACK_WEBHOOK_URL'] }, 'w1'],
    [daysAgo(8), 'alex@example.com', 'app.created', 'chat', { repo: 'acme/chat' }, 'w1'],
    [daysAgo(10), 'jordan@example.com', 'app.created', 'discord-bot', { repo: 'jlee/discord-bot' }, 'w2'],
    [daysAgo(11), 'alex@example.com', 'storage.enabled', 'worker', { retentionDays: 30 }, 'w1'],
    [daysAgo(12), 'jordan@example.com', 'app.created', 'blog', { repo: 'jlee/blog' }, 'w2'],
    [daysAgo(14), 'alex@example.com', 'job.create', 'storefront', { job: 'sitemap', schedule: 'every day at 04:00 UTC' }, 'w1'],
    [daysAgo(18), 'sam@example.com', 'app.created', 'crawler', { repo: 'acme/crawler' }, 'w1'],
    [daysAgo(20), 'alex@example.com', 'app.updated', 'storefront', { tier: 'reliable', replicas: 2 }, 'w1'],
  ] as [string, string, string, string | null, Record<string, unknown>, string][]
).map(([at, actorEmail, action, appName, detail, workspaceId], i) => ({ id: 50 + i, at, actorEmail, action, appName, detail, workspaceId }))
