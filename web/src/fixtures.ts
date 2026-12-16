// Sample data for Storybook stories and the mock API. Shaped exactly like
// the API (docs/API.md) and modeled on real apps, so stories show what the
// platform looks like rather than lorem ipsum. Every name here is made up:
// the acme workspace, example.com people, *.airstrip.test addresses.

import { defaultFeatures } from './lib/flagKeys.ts'
import { fallbackTierLimits } from './lib/limits.ts'
import type { App, AuditEvent, Billing, DatabaseInfo, Domain, GitHubStatus, InviteInfo, CronJob, CronRun, DbResult, DbTable, Deployment, EgressConnection, EgressHost, EgressResult, EnvVar, Invite, LogLine, Meta, MetricRangeName, MetricsResult, OperatorDatabase, OperatorUser, OperatorWorkspace, Plan, Repo, RepoConfig, ScanFinding, StorageObject, TierLimits, User, Workspace, WorkspaceMember } from './api/types.ts'

const minutesAgo = (m: number) => new Date(Date.now() - m * 60_000).toISOString()

export const meta: Meta = {
  platform: 'airstrip',
  productName: 'Airstrip',
  stage: 'sandbox',
  baseDomain: 'airstrip.test',
  githubAppSlug: 'airstrip',
  signInConfigured: true,
  githubAppConfigured: true,
  githubInstallUrl: 'https://github.com/apps/airstrip/installations/new',
  authGating: true,
  authRedirectUri: 'https://auth.airstrip.test/callback',
  features: { ...defaultFeatures },
  tierLimits: { standard: fallbackTierLimits.standard, reliable: fallbackTierLimits.reliable },
}

/** What a Standard app may be raised to; Reliable raises every one of them. */
export const standardLimits: TierLimits = fallbackTierLimits.standard
export const reliableLimits: TierLimits = fallbackTierLimits.reliable

// --- People and workspaces --------------------------------------------------

/** The workspace most stories live in, as its owner sees it. */
export const acme: Workspace = { id: 'w1', slug: 'acme', name: 'Acme', role: 'owner', scanVulnerabilities: 'warn', scanSecrets: 'block', createdAt: minutesAgo(60 * 24 * 30) }
/** A second workspace the same person is only a member of. */
export const sideProjects: Workspace = { id: 'w2', slug: 'side-projects', name: 'Side projects', role: 'member', scanVulnerabilities: 'warn', scanSecrets: 'block', createdAt: minutesAgo(60 * 24 * 12) }
export const workspaces: Workspace[] = [acme, sideProjects]

const avatar = (login: string) => `https://avatars.example.com/${login}.png`

/** Owner of acme and a platform operator: sees every card on the Admin page. */
export const admin: User = { id: 'u1', login: 'alexg', email: 'alex@example.com', name: 'Alex Griffiths', avatarUrl: avatar('alexg'), operator: true, workspace: acme, features: { ...defaultFeatures } }
/** A plain member of acme, not an operator. */
export const member: User = { id: 'u2', login: 'samo', email: 'sam@example.com', name: 'Sam Okafor', avatarUrl: avatar('samo'), operator: false, workspace: { ...acme, role: 'member' }, features: { ...defaultFeatures } }
/** A workspace admin who is not an operator: workspace cards only. */
export const workspaceAdmin: User = { ...member, workspace: { ...acme, role: 'admin' } }

export const members: WorkspaceMember[] = [
  { userId: 'u1', login: 'alexg', email: 'alex@example.com', name: 'Alex Griffiths', avatarUrl: avatar('alexg'), role: 'owner', joinedAt: minutesAgo(60 * 24 * 30) },
  { userId: 'u2', login: 'samo', email: 'sam@example.com', name: 'Sam Okafor', avatarUrl: avatar('samo'), role: 'admin', joinedAt: minutesAgo(60 * 24 * 20) },
  { userId: 'u3', login: 'priyan', email: 'priya@example.com', name: 'Priya Natarajan', avatarUrl: avatar('priyan'), role: 'member', joinedAt: minutesAgo(60 * 24 * 3) },
]

export const invites: Invite[] = [
  { id: 'i1', email: 'jordan@example.com', role: 'member', invitedBy: 'alex@example.com', createdAt: minutesAgo(60 * 5), expiresAt: new Date(Date.now() + 7 * 24 * 60 * 60_000).toISOString(), url: 'https://airstrip.test/invites/inv_7f3k2c9d' },
]

export const operatorUsers: OperatorUser[] = [
  { id: 'u1', login: 'alexg', email: 'alex@example.com', name: 'Alex Griffiths', avatarUrl: avatar('alexg'), operator: true, createdAt: minutesAgo(60 * 24 * 30), lastSeen: minutesAgo(3) },
  { id: 'u2', login: 'samo', email: 'sam@example.com', name: 'Sam Okafor', avatarUrl: avatar('samo'), operator: false, createdAt: minutesAgo(60 * 24 * 20), lastSeen: minutesAgo(60 * 26) },
  { id: 'u3', login: 'priyan', email: 'priya@example.com', name: 'Priya Natarajan', avatarUrl: avatar('priyan'), operator: false, createdAt: minutesAgo(60 * 24 * 3), lastSeen: minutesAgo(60 * 24 * 3) },
  { id: 'u4', login: 'jlee', email: 'jordan@example.com', name: 'Jordan Lee', avatarUrl: avatar('jlee'), operator: false, createdAt: minutesAgo(60 * 24 * 12), lastSeen: minutesAgo(60 * 24 * 1) },
]

export const operatorWorkspaces: OperatorWorkspace[] = [
  { id: 'w1', slug: 'acme', name: 'Acme', members: 3, apps: 3, createdAt: acme.createdAt, billingExempt: false },
  { id: 'w2', slug: 'side-projects', name: 'Side projects', members: 2, apps: 0, createdAt: sideProjects.createdAt, billingExempt: true },
]

function deployment(partial: Partial<Deployment> & Pick<Deployment, 'number' | 'status'>): Deployment {
  const done = partial.status === 'live' || partial.status === 'superseded'
  return {
    id: `d${partial.number}`,
    artifact: '',
    note: '',
    appId: 'a1',
    commitSha: '35d0dee0c6f2a1b9e4d7c3f8a2b1c0d9e8f7a6b5',
    commitMessage: 'Resync Dex periodic to recover from reboot',
    trigger: 'push',
    triggeredBy: 'github',
    buildStatus: done ? 'succeeded' : 'pending',
    rolloutStatus: done ? 'succeeded' : 'pending',
    imageUri: done ? '123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/echo@sha256:9f3c…' : '',
    scanPassed: done ? true : null,
    scanFindings: [],
    scanSummary: '',
    scanBlocked: '',
    stackEvent: '',
    startedAt: minutesAgo(125),
    finishedAt: done ? minutesAgo(122) : null,
    ...partial,
  }
}

export const liveDeployment = deployment({ number: 14, status: 'live' })

export const buildingDeployment = deployment({
  number: 15,
  status: 'building',
  commitSha: 'a91c2ef7b3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8',
  commitMessage: 'Note the Firefox private-window edge case on the sign-in page',
  buildStatus: 'running',
  startedAt: minutesAgo(1),
})

export const deployingDeployment = deployment({
  number: 15,
  status: 'deploying',
  commitSha: 'a91c2ef7b3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8',
  commitMessage: 'Note the Firefox private-window edge case on the sign-in page',
  buildStatus: 'succeeded',
  rolloutStatus: 'running',
  scanPassed: true,
  imageUri: '123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/echo@sha256:1a2b…',
  stackEvent: 'ECS deployment in progress: 1 of 2 tasks healthy',
  startedAt: minutesAgo(3),
})

export const scanFindings: ScanFinding[] = [
  {
    kind: 'vuln',
    id: 'GHSA-f82v-jwr5-mffw',
    package: 'next',
    path: 'workspace/node_modules/next/package.json',
    installed: '15.0.0',
    fixed: '15.2.3',
    severity: 'CRITICAL',
    title: 'Next.js: authorization bypass in middleware',
    url: 'https://github.com/advisories/GHSA-f82v-jwr5-mffw',
    line: 0,
    advice:
      'Update next to 15.2.3 or later: run `npm install next@15.2.3` and push. If next is not in your package.json, another package brought it in; add `"overrides": { "next": "^15.2.3" }` to package.json, run `npm install`, and push.',
  },
  {
    kind: 'vuln',
    id: 'CVE-2023-44270',
    package: 'postcss',
    path: 'workspace/node_modules/postcss/package.json',
    installed: '8.4.30',
    fixed: '8.4.31',
    severity: 'HIGH',
    title: 'PostCSS: improper input validation in the line-return handling',
    url: 'https://avd.aquasec.com/nvd/cve-2023-44270',
    line: 0,
    advice:
      'Update postcss to 8.4.31 or later: run `npm install postcss@8.4.31` and push. If postcss is not in your package.json, another package brought it in; add `"overrides": { "postcss": "^8.4.31" }` to package.json, run `npm install`, and push.',
  },
  {
    kind: 'secret',
    id: 'aws-access-key-id',
    package: '',
    path: 'workspace/.env.production',
    installed: '',
    fixed: '',
    severity: 'CRITICAL',
    title: 'AWS Access Key ID',
    url: '',
    line: 3,
    advice:
      'An AWS Access Key ID is checked into workspace/.env.production (line 3). Remove it from the repository, rotate it, and put the value under Settings → Variables instead; the app reads it as an environment variable.',
  },
]

export const scanFailedDeployment = deployment({
  number: 12,
  status: 'failed',
  commitSha: 'c31c0231e4d5f6a7b8c9d0e1f2a3b4c5d6e7f8a9',
  commitMessage: 'Replace Cognito with Dex',
  trigger: 'manual',
  triggeredBy: 'alex@example.com',
  buildStatus: 'failed',
  rolloutStatus: 'skipped',
  scanPassed: false,
  scanFindings,
  scanBlocked: 'secrets',
  scanSummary:
    "The security scan kept this build off: 1 secret in the app's files, which this workspace blocks. It also reported 2 known vulnerabilities in the app's dependencies with a fix available. Each one below says what to update.",
  stackEvent: "The security scan kept this build off: 1 secret in the app's files, which this workspace blocks.",
  startedAt: minutesAgo(60 * 49),
  finishedAt: minutesAgo(60 * 49 - 4),
})

/**
 * Live, with what the scan found on it: the workspace warns about
 * vulnerabilities, so the deployment went out and the findings are reported.
 */
export const warnedScanDeployment = deployment({
  number: 1,
  status: 'live',
  commitSha: 'e2f7c1a9b3d5e7f9a1b3c5d7e9f1a3b5c7d9e1f3',
  commitMessage: 'Initial commit',
  scanPassed: true,
  scanFindings: [scanFindings[0], scanFindings[1]],
  scanSummary:
    "The security scan reported 2 known vulnerabilities in the app's dependencies with a fix available. This workspace warns about vulnerabilities, so the deployment went live. Each one below says what to update.",
  startedAt: minutesAgo(60 * 24 * 6),
  finishedAt: minutesAgo(60 * 24 * 6 - 2),
})

/** A build from before findings were recorded (or a push failure): failed at the scan step with nothing to show. */
export const pushFailedDeployment = deployment({
  number: 8,
  status: 'failed',
  commitSha: '9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b',
  commitMessage: 'Add storage upload',
  buildStatus: 'failed',
  rolloutStatus: 'skipped',
  scanPassed: false,
  scanSummary:
    'The build stopped at the security scan or the image push, and no findings could be read back (builds from before findings were recorded, or a push failure). The Build log panel below has the scan table and the push output.',
  stackEvent: 'The image could not be pushed after a clean security scan; the build log has the details',
  startedAt: minutesAgo(60 * 90),
  finishedAt: minutesAgo(60 * 90 - 5),
})

export const rolloutFailedDeployment = deployment({
  number: 11,
  status: 'failed',
  commitSha: '1df103a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3',
  commitMessage: 'Fix CI permission',
  buildStatus: 'succeeded',
  rolloutStatus: 'failed',
  scanPassed: true,
  imageUri: '123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/echo@sha256:77aa…',
  stackEvent: 'Resource handler returned message: "Circuit breaker triggered: task failed health checks"',
  startedAt: minutesAgo(60 * 52),
  finishedAt: minutesAgo(60 * 52 - 9),
})

export const deployments: Deployment[] = [
  buildingDeployment,
  liveDeployment,
  deployment({
    number: 13,
    status: 'superseded',
    commitSha: '5f0ff8f2a3b4c5d6e7f8a9b0c1d2e3f4a5b6c7d8',
    commitMessage: 'Fix deadlock',
    trigger: 'manual',
    triggeredBy: 'alex@example.com',
    startedAt: minutesAgo(60 * 26),
    finishedAt: minutesAgo(60 * 26 - 3),
  }),
  scanFailedDeployment,
  rolloutFailedDeployment,
  deployment({
    number: 10,
    status: 'superseded',
    commitSha: '6cb84aa1f2e3d4c5b6a7f8e9d0c1b2a3f4e5d6c7',
    commitMessage: 'SSM put parameter',
    trigger: 'rollback',
    triggeredBy: 'alex@example.com',
    startedAt: minutesAgo(60 * 70),
    finishedAt: minutesAgo(60 * 70 - 2),
  }),
  pushFailedDeployment,
]

const GB = 1024 ** 3

/** What every app's Postgres comes with. */
export const databaseLimits: DatabaseInfo['limits'] = {
  connections: 10,
  storageGb: 2,
  statementTimeout: '30s',
  idleTransaction: '60s',
  lockTimeout: '5s',
  workMem: '8MB',
  tempDisk: '512MB',
}

export const database: DatabaseInfo = {
  limits: databaseLimits,
  state: 'ok',
  readOnly: false,
  until: null,
  reason: '',
  sizeBytes: Math.round(1.2 * GB),
  measuredAt: minutesAgo(4),
}

/** Cooling down for the next hour after holding every connection busy. */
export const databaseCooldown: DatabaseInfo = {
  ...database,
  state: 'cooldown',
  until: new Date(Date.now() + 60 * 60_000).toISOString(),
  reason: 'Your app kept all 10 connections busy for 20 minutes. New connections are refused until the cooldown ends; the ones already open keep working.',
  sizeBytes: Math.round(1.7 * GB),
}

export const databaseNotice: DatabaseInfo = {
  ...database,
  state: 'notice',
  reason: 'Your app has held 9 of its 10 connections open for the last 10 minutes. If it stays there, connections will be limited for a while.',
  sizeBytes: Math.round(1.7 * GB),
}

export const databaseSuspended: DatabaseInfo = {
  ...database,
  state: 'suspended',
  reason: 'Your app saturated its database again right after two cooldowns. Connections stay closed until it is resumed.',
  sizeBytes: Math.round(1.7 * GB),
}

export const databaseReadOnly: DatabaseInfo = {
  ...database,
  readOnly: true,
  sizeBytes: 2 * GB,
}

export const echo: App = {
  id: 'a1',
  name: 'echo',
  slug: 'echo-7f3k',
  workspaceId: 'w1',
  url: 'https://echo-7f3k.airstrip.test',
  kind: 'web',
  managedByConfig: [],
  hasIcon: false,
  runtime: 'container',
  runtimeLabel: 'Container',
  detectedRuntime: 'container',
  runtimeReason: 'A Node server runs as a container.',
  runtimeNotice: '',
  runtimeNoticeAt: null,
  staticMode: '',
  runtimes: [
    { runtime: 'static', label: 'Static site', ok: false, reason: 'a static site needs a build that produces files; this app’s build produces a server' },
    { runtime: 'serverless', label: 'Serverless', ok: false, reason: 'serverless needs a framework adapter, which exists for Next.js and Nuxt; Node runs as a container' },
    { runtime: 'container', label: 'Container', ok: true },
  ],
  ownerId: 'u1',
  ownerEmail: 'alex@example.com',
  repoId: 101,
  repoFullName: 'acme/echo',
  defaultBranch: 'main',
  rootDir: '',
  framework: 'next',
  builder: 'buildpacks',
  buildCommand: 'npm run build',
  startCommand: 'npm start',
  outputDir: '',
  port: 8080,
  healthPath: '/',
  cpu: 256,
  memoryMb: 512,
  replicas: 1,
  hasDatabase: true,
  hasCache: false,
  requireAuth: true,
  hasStorage: false,
  storageRetentionDays: 0,
  notify: true, tier: 'standard',
  limits: fallbackTierLimits.standard,
  status: 'active',
  createdAt: minutesAgo(60 * 24 * 6),
  updatedAt: minutesAgo(122),
  latestDeployment: liveDeployment,
  database,
}

/** The same app on Reliable: higher ceilings everywhere. */
export const echoReliable: App = { ...echo, tier: 'reliable', limits: fallbackTierLimits.reliable }
/** At its Standard ceilings on every control, so Settings offers Reliable. */
export const echoAtCeiling: App = { ...echo, cpu: 512, memoryMb: 1024, replicas: 1 }
export const echoBuilding: App = { ...echo, latestDeployment: buildingDeployment }
export const echoFailed: App = { ...echo, latestDeployment: rolloutFailedDeployment }

export const hello: App = {
  ...echo,
  id: 'a2',
  name: 'hello',
  slug: 'hello-2c9d',
  url: 'https://hello-2c9d.airstrip.test',
  ownerId: 'u2',
  ownerEmail: 'sam@example.com',
  repoId: 102,
  repoFullName: 'acme/hello',
  framework: 'static',
  builder: 'static',
  buildCommand: '',
  startCommand: '',
  outputDir: 'public',
  hasDatabase: false,
  database: undefined,
  requireAuth: false,
  updatedAt: minutesAgo(60 * 24 * 6),
  latestDeployment: { ...warnedScanDeployment, id: 'd1', appId: 'a2' },
}

/** A web app someone stopped from Settings → Size: last deploy live, 0 instances. */
export const echoPaused: App = { ...echo, replicas: 0 }
/** A Next.js app on the serverless runtime, and a Vite site on static files. */
export const storefront: App = {
  ...echo, id: 'a-storefront', name: 'storefront', slug: 'storefront-7f3k', url: 'https://storefront-7f3k.sandbox.airstrip.test', framework: 'next',
  runtime: 'serverless', runtimeLabel: 'Serverless', detectedRuntime: 'serverless', runtimeReason: 'Next.js deploys serverless through its adapter, so nothing stays up between requests.',
  runtimes: [
    { runtime: 'static', label: 'Static site', ok: false, reason: 'a static site needs a build that produces files; this app’s build produces a server' },
    { runtime: 'serverless', label: 'Serverless', ok: true },
    { runtime: 'container', label: 'Container', ok: true },
  ],
  hasCache: false, database: undefined, hasDatabase: false,
}
export const docsSite: App = {
  ...echo, id: 'a-docs', name: 'docs', slug: 'docs-2k9q', url: 'https://docs-2k9q.sandbox.airstrip.test', framework: 'vite', builder: 'static', outputDir: 'dist', startCommand: '',
  runtime: 'static', runtimeLabel: 'Static site', detectedRuntime: 'static', runtimeReason: 'Vite builds static files; nothing runs.', staticMode: 'spa',
  runtimes: [
    { runtime: 'static', label: 'Static site', ok: true },
    { runtime: 'serverless', label: 'Serverless', ok: false, reason: 'serverless needs a framework adapter, which exists for Next.js and Nuxt; Vite runs as a container' },
    { runtime: 'container', label: 'Container', ok: true },
  ],
  hasCache: false, hasDatabase: false, database: undefined, hasStorage: false,
}
/** A container app whose last deployment moved it there: the banner. */
export const echoMoved: App = { ...echo, runtimeNotice: 'This app now runs as a container. Deployment #15 found that socket.io needs a server that stays up (websockets), so this app runs as a container. Same address; billed by the hour from now on.', runtimeNoticeAt: minutesAgo(4) }
/** A container app that could run serverless: the offer on the Overview. */
export const echoCouldBeServerless: App = { ...storefront, runtime: 'container', runtimeLabel: 'Container', name: 'shop', slug: 'shop-1a2b' }

/** Its database is cooling down for the next hour. */
export const echoThrottled: App = { ...echo, database: databaseCooldown }
/** Its database is suspended after repeated saturation; a workspace admin resumes it. */
export const echoSuspended: App = { ...echo, database: databaseSuspended }
/** Its database is full: reads work, writes fail. */
export const echoReadOnly: App = { ...echo, database: databaseReadOnly }

/** A job app: no address, its command runs every night. */
export const salesSync: App = {
  ...echo,
  id: 'a3',
  name: 'sales-sync',
  slug: 'sales-sync-a1b2',
  url: '',
  repoId: 3,
  repoFullName: 'acme/sales-sync',
  framework: 'python',
  builder: 'buildpacks',
  buildCommand: '',
  startCommand: 'python sync.py',
  outputDir: '',
  replicas: 0,
  hasDatabase: true,
  hasCache: false,
  requireAuth: false,
  hasStorage: false,
  storageRetentionDays: 0,
  kind: 'job',
  job: {
    name: 'run',
    schedule: '0 2 * * *',
    scheduleExpression: 'cron(0 2 * * ? *)',
    scheduleText: 'every day at 02:00 UTC',
    command: 'python sync.py',
    timeoutMinutes: 60,
    enabled: true,
    createdBy: 'alex@example.com',
    createdAt: minutesAgo(60 * 24 * 12),
    updatedAt: minutesAgo(60 * 24 * 3),
  },
  latestDeployment: { ...liveDeployment, id: 'd4', appId: 'a3', number: 4, commitMessage: 'Fix date parsing for month boundaries' },
  database: { ...database, sizeBytes: Math.round(0.3 * GB) },
}

export const apps: App[] = [echo, hello, salesSync]

/** Operator: the one database server and who is on it. */
export const operatorDatabase: OperatorDatabase = {
  enabled: true,
  instance: {
    maxConnections: 112,
    connections: 27,
    cpuPercent: 38,
    storageBytes: Math.round(6.1 * GB),
    allocatedBytes: 20 * GB,
    sampledAt: minutesAgo(1),
  },
  apps: [
    { slug: 'echo-7f3k', name: 'echo', ownerEmail: 'alex@example.com', backends: 4, limit: 10, activeShare: 0.41, sizeBytes: Math.round(1.2 * GB), state: 'ok', readOnly: false, until: null, incidents24h: 0 },
    { slug: 'sales-sync-a1b2', name: 'sales-sync', ownerEmail: 'alex@example.com', backends: 10, limit: 10, activeShare: 0.33, sizeBytes: Math.round(1.7 * GB), state: 'cooldown', readOnly: false, until: databaseCooldown.until, incidents24h: 2 },
    { slug: 'invoices-9e2f', name: 'invoices', ownerEmail: 'sam@example.com', backends: 1, limit: 10, activeShare: 0.02, sizeBytes: 2 * GB, state: 'ok', readOnly: true, until: null, incidents24h: 0 },
    { slug: 'crawler-4d8a', name: 'crawler', ownerEmail: 'sam@example.com', backends: 0, limit: 10, activeShare: 0, sizeBytes: Math.round(0.4 * GB), state: 'suspended', readOnly: false, until: null, incidents24h: 5 },
  ],
}


export const envVars: EnvVar[] = [
  { key: 'DATABASE_URL', updatedBy: 'airstrip', updatedAt: minutesAgo(60 * 24 * 6) },
  { key: 'GOOGLE_CLIENT_ID', updatedBy: 'alex@example.com', updatedAt: minutesAgo(60 * 24 * 2) },
  { key: 'NEXTAUTH_SECRET', updatedBy: 'alex@example.com', updatedAt: minutesAgo(60 * 24 * 2) },
]

export const runtimeLogs: LogLine[] = [
  { ts: minutesAgo(9), message: '  ▲ Next.js 15.4.2' },
  { ts: minutesAgo(9), message: '  - Local:        http://0.0.0.0:8080' },
  { ts: minutesAgo(9), message: ' ✓ Ready in 812ms' },
  { ts: minutesAgo(7), message: ' GET / 200 in 41ms' },
  { ts: minutesAgo(7), message: ' GET /api/session 200 in 9ms' },
  { ts: minutesAgo(4), message: "prisma:error Can't reach database server at `airstrip-data.cluster-c1.us-east-1.rds.amazonaws.com:5432`" },
  { ts: minutesAgo(4), message: ' GET /api/items 500 in 2011ms' },
  { ts: minutesAgo(2), message: ' GET /api/items 200 in 38ms' },
]

export const buildLogs: LogLine[] = [
  { ts: minutesAgo(3), message: '[Container] Cloning acme/echo@a91c2ef' },
  { ts: minutesAgo(3), message: '[Container] pack build 123456789012.dkr.ecr.us-east-1.amazonaws.com/airstrip/echo:a91c2ef --builder heroku/builder:24' },
  { ts: minutesAgo(2), message: '===> DETECTING' },
  { ts: minutesAgo(2), message: 'heroku/nodejs-engine 4.1.0' },
  { ts: minutesAgo(2), message: 'heroku/nodejs-npm-install 4.1.0' },
  { ts: minutesAgo(2), message: '===> BUILDING' },
  { ts: minutesAgo(1), message: '[Installing Node.js distribution] Node.js version 22.11.0 (from package.json engines)' },
  { ts: minutesAgo(1), message: '[Installing node modules] Running npm ci' },
]

export const repos: Repo[] = [
  { id: 101, fullName: 'acme/echo', name: 'echo', private: true, defaultBranch: 'main', pushedAt: minutesAgo(125), appName: 'echo', installationId: 5011 },
  { id: 103, fullName: 'acme/invoices', name: 'invoices', private: true, defaultBranch: 'main', pushedAt: minutesAgo(60 * 5), appName: null, installationId: 5011 },
  { id: 102, fullName: 'acme/hello', name: 'hello', private: false, defaultBranch: 'main', pushedAt: minutesAgo(60 * 24 * 6), appName: 'hello', installationId: 5011 },
  { id: 104, fullName: 'acme/portal', name: 'portal', private: true, defaultBranch: 'main', pushedAt: minutesAgo(30), appName: null, installationId: 5011 },
  { id: 105, fullName: 'acme/bff', name: 'bff', private: true, defaultBranch: 'develop', pushedAt: minutesAgo(60 * 3), appName: null, installationId: 5012 },
]

export const plan: Plan = {
  framework: 'next',
  builder: 'buildpacks',
  buildCommand: 'npm run build',
  startCommand: 'npm start',
  outputDir: '',
  port: 8080,
  notes: ['Found next in package.json dependencies.', 'Buildpacks will install node_modules in place, which Next.js needs.'],
  headSha: 'a91c2ef7b3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8',
  headMessage: 'Note the Firefox private-window edge case on the sign-in page',
  config: null,
  runtime: 'container',
  runtimeReason: 'A Node server runs as a container.',
  staticMode: '',
  adapter: '',
  runtimes: echo.runtimes,
}

export const audit: AuditEvent[] = [
  { id: 9, at: minutesAgo(1), actorEmail: 'github', action: 'deployment.started', appName: 'echo', detail: { number: 15, trigger: 'push' } },
  { id: 8, at: minutesAgo(122), actorEmail: 'github', action: 'deployment.live', appName: 'echo', detail: { number: 14 } },
  { id: 7, at: minutesAgo(60 * 24 * 2), actorEmail: 'alex@example.com', action: 'env.set', appName: 'echo', detail: { keys: ['GOOGLE_CLIENT_ID', 'NEXTAUTH_SECRET'] } },
  { id: 6, at: minutesAgo(60 * 26), actorEmail: 'alex@example.com', action: 'app.updated', appName: 'echo', detail: { requireAuth: true } },
  { id: 5, at: minutesAgo(60 * 49), actorEmail: 'alex@example.com', action: 'deployment.failed', appName: 'echo', detail: { number: 12, reason: 'scan' } },
  { id: 4, at: minutesAgo(60 * 24 * 6), actorEmail: 'sam@example.com', action: 'app.created', appName: 'hello', detail: { repo: 'acme/hello' } },
  { id: 3, at: minutesAgo(60 * 24 * 6), actorEmail: 'alex@example.com', action: 'database.provisioned', appName: 'echo', detail: {} },
  { id: 2, at: minutesAgo(60 * 24 * 6), actorEmail: 'alex@example.com', action: 'app.created', appName: 'echo', detail: { repo: 'acme/echo' } },
]

// --- Database tab -----------------------------------------------------------

export const dbTables: DbTable[] = [
  {
    schema: 'public', name: 'accounts', rows: 1204, sizeBytes: 319_488,
    columns: [
      { name: 'id', type: 'bigint', nullable: false, primaryKey: true },
      { name: 'name', type: 'text', nullable: false, primaryKey: false },
      { name: 'plan', type: 'text', nullable: false, primaryKey: false },
      { name: 'created_at', type: 'timestamp with time zone', nullable: false, primaryKey: false },
    ],
  },
  {
    schema: 'public', name: 'items', rows: 18_920, sizeBytes: 9_854_976,
    columns: [
      { name: 'id', type: 'bigint', nullable: false, primaryKey: true },
      { name: 'account_id', type: 'bigint', nullable: false, primaryKey: false },
      { name: 'name', type: 'text', nullable: true, primaryKey: false },
      { name: 'amount', type: 'numeric(12,2)', nullable: false, primaryKey: false },
      { name: 'paid', type: 'boolean', nullable: false, primaryKey: false },
      { name: 'meta', type: 'jsonb', nullable: true, primaryKey: false },
      { name: 'created_at', type: 'timestamp with time zone', nullable: false, primaryKey: false },
    ],
  },
  {
    schema: 'public', name: 'sessions', rows: 311, sizeBytes: 98_304,
    columns: [
      { name: 'id', type: 'uuid', nullable: false, primaryKey: true },
      { name: 'user_id', type: 'bigint', nullable: false, primaryKey: false },
      { name: 'expires_at', type: 'timestamp with time zone', nullable: false, primaryKey: false },
    ],
  },
  {
    schema: 'public', name: 'users', rows: 1198, sizeBytes: 286_720,
    columns: [
      { name: 'id', type: 'bigint', nullable: false, primaryKey: true },
      { name: 'email', type: 'text', nullable: false, primaryKey: false },
      { name: 'name', type: 'text', nullable: true, primaryKey: false },
      { name: 'role', type: 'text', nullable: false, primaryKey: false },
      { name: 'verified', type: 'boolean', nullable: false, primaryKey: false },
      { name: 'created_at', type: 'timestamp with time zone', nullable: false, primaryKey: false },
    ],
  },
]

const names = ['Alex Griffiths', 'Sam Okafor', 'Priya Natarajan', null, 'Ops bot', 'Jordan Lee', 'Mina Haddad', 'Tom Baxter']
const roles = ['admin', 'member', 'member', 'member', 'service', 'member', 'member', 'member']

export function userRows(offset = 0, limit = 50): (string | null)[][] {
  return Array.from({ length: limit }, (_, i) => {
    const n = 1198 - offset - i
    if (n <= 0) return null
    const j = (offset + i) % names.length
    return [
      String(n),
      j === 3 ? `test+${n}@example.com` : `${(names[j] ?? 'x').split(' ')[0].toLowerCase()}${n % 7 === 0 ? n : ''}@example.com`,
      names[j],
      roles[j],
      j === 3 ? 'f' : 't',
      new Date(Date.now() - (offset + i) * 3_600_000 * 5).toISOString().replace('T', ' ').replace('Z', '+00'),
    ]
  }).filter((r): r is (string | null)[] => r !== null)
}

export function itemRows(offset = 0, limit = 50): (string | null)[][] {
  const labels = ['Invoice 2026-09 draft', 'Retainer', null, 'Consulting, August', 'Hosting', 'Design sprint', 'Support plan']
  return Array.from({ length: limit }, (_, i) => {
    const n = 18_920 - offset - i
    if (n <= 0) return null
    const j = (offset + i) % labels.length
    return [
      String(n),
      String(7 + ((offset + i) % 40)),
      labels[j],
      (((offset + i) * 137) % 9000 + 50).toFixed(2),
      j % 3 === 0 ? 'f' : 't',
      j === 1 ? '{"tags": ["monthly"], "po": null}' : null,
      new Date(Date.now() - (offset + i) * 1_800_000).toISOString().replace('T', ' ').replace('Z', '+00'),
    ]
  }).filter((r): r is (string | null)[] => r !== null)
}

export const usersResult: DbResult = {
  columns: dbTables[3].columns.map((c) => ({ name: c.name, type: c.type })),
  rows: userRows(0, 50),
  rowCount: 50,
  truncated: true,
  command: 'SELECT',
  durationMs: 9,
}

export const itemsResult: DbResult = {
  columns: dbTables[1].columns.map((c) => ({ name: c.name, type: c.type })),
  rows: itemRows(0, 50),
  rowCount: 50,
  truncated: true,
  command: 'SELECT',
  durationMs: 14,
}

export const aggregateResult: DbResult = {
  columns: [
    { name: 'email', type: 'text' },
    { name: 'items', type: 'bigint' },
  ],
  rows: [
    ['alex@example.com', '412'],
    ['sam@example.com', '96'],
    ['priya@example.com', '3'],
  ],
  rowCount: 3,
  truncated: false,
  command: 'SELECT',
  durationMs: 12,
}

// --- Storage tab ------------------------------------------------------------

export const storageBucket = 'airstrip-app-echo-123456789012'

export const storageObjects: StorageObject[] = [
  { key: 'uploads/logo-acme.png', size: 49_357, lastModified: minutesAgo(120), etag: '9f3c1a', contentType: 'image/png' },
  { key: 'uploads/export-2026-09-02.csv', size: 1_992_294, lastModified: minutesAgo(60 * 26), etag: 'b21e77', contentType: 'text/csv' },
  { key: 'uploads/avatar-u1198.jpg', size: 217_088, lastModified: minutesAgo(60 * 72), etag: 'c0ffee', contentType: 'image/jpeg' },
  { key: 'uploads/invoices/inv-0912.pdf', size: 88_120, lastModified: minutesAgo(60 * 5), etag: 'd4d4d4', contentType: 'application/pdf' },
  { key: 'uploads/invoices/inv-0913.pdf', size: 91_004, lastModified: minutesAgo(60 * 4), etag: 'e5e5e5', contentType: 'application/pdf' },
  { key: 'exports/2026-08.json', size: 4_120_100, lastModified: minutesAgo(60 * 24 * 5), etag: 'f6f6f6', contentType: 'application/json' },
  { key: 'exports/2026-09.json', size: 2_003_320, lastModified: minutesAgo(60 * 24 * 1), etag: 'a7a7a7', contentType: 'application/json' },
  { key: 'README.md', size: 1_204, lastModified: minutesAgo(60 * 24 * 6), etag: '111111', contentType: 'text/markdown' },
]

// --- Metrics ----------------------------------------------------------------

const RANGES: Record<MetricRangeName, { length: number; period: number }> = {
  '1h': { length: 3600, period: 60 },
  '6h': { length: 6 * 3600, period: 300 },
  '24h': { length: 24 * 3600, period: 900 },
  '7d': { length: 7 * 24 * 3600, period: 3600 },
}

/** Deterministic, plausible-looking series for one range. */
export function metricsFor(range: MetricRangeName, seed = 7): MetricsResult {
  const { length, period } = RANGES[range]
  const end = Math.floor(Date.now() / 60_000) * 60_000
  const start = end - length * 1000
  const n = Math.floor(length / period)
  const wave = (i: number, k: number) => 0.5 + 0.5 * Math.sin((i + seed) / k)
  const pt = (i: number, v: number) => ({ t: new Date(start + i * period * 1000).toISOString(), v: Math.round(v * 100) / 100 })
  return {
    range,
    periodSeconds: period,
    start: new Date(start).toISOString(),
    end: new Date(end).toISOString(),
    runtime: 'container',
    series: {
      latency: Array.from({ length: n }, (_, i) => pt(i, 40 + 120 * wave(i, 7) * wave(i, 11))),
      cpu: Array.from({ length: n }, (_, i) => pt(i, 6 + 30 * wave(i, 5) * wave(i, 13))),
      memory: Array.from({ length: n }, (_, i) => pt(i, 38 + 6 * wave(i, 40))),
      requests: Array.from({ length: n }, (_, i) => pt(i, Math.round((period / 60) * (4 + 40 * wave(i, 7) * wave(i, 3))))),
      errors5xx: Array.from({ length: n }, (_, i) => pt(i, i % 17 === 4 ? Math.round(1 + 3 * wave(i, 2)) : 0)),
    },
    deployments: [
      { number: 14, at: new Date(end - length * 1000 * 0.62).toISOString(), status: 'superseded' },
      { number: 15, at: new Date(end - length * 1000 * 0.2).toISOString(), status: 'live' },
    ],
  }
}

/** Deterministic egress sample for one range: what a small Next app talks to. */
export function egressFor(range: MetricRangeName, seed = 3): EgressResult {
  const { length } = RANGES[range]
  const end = Math.floor(Date.now() / 60_000) * 60_000
  const start = end - length * 1000
  const scale = Math.max(1, Math.round(length / 3600))
  const at = (f: number) => new Date(end - length * 1000 * f).toISOString()
  const n = (base: number, k: number) => Math.round(base * scale * (0.6 + 0.4 * Math.abs(Math.sin(seed * k))))
  const hosts: EgressHost[] = [
    { name: 'api.openai.com', queries: n(41, 1), failed: 0, lastSeen: at(0.01), addresses: ['104.18.32.47', '172.64.155.209'] },
    { name: 'hooks.slack.com', queries: n(12, 2), failed: 0, lastSeen: at(0.08), addresses: ['3.5.30.240'] },
    { name: 'api.github.com', queries: n(9, 3), failed: 0, lastSeen: at(0.2), addresses: ['140.82.113.5'] },
    { name: 'sts.us-east-1.amazonaws.com', queries: n(6, 4), failed: 0, lastSeen: at(0.3), addresses: ['52.46.152.216'] },
    { name: 'airstrip-app-invoices-123456789012.s3.us-east-1.amazonaws.com', queries: n(5, 5), failed: 0, lastSeen: at(0.35), addresses: ['52.217.203.1'] },
    { name: 'metrics.example-analytics.io', queries: n(3, 6), failed: n(3, 6), lastSeen: at(0.5), addresses: [] },
  ]
  const connections: EgressConnection[] = [
    { address: '104.18.32.47', port: 443, protocol: 'tcp', host: 'api.openai.com', bytes: n(1_850_000, 7), flows: n(38, 8), lastSeen: at(0.01) },
    { address: '172.64.155.209', port: 443, protocol: 'tcp', host: 'api.openai.com', bytes: n(420_000, 9), flows: n(11, 10), lastSeen: at(0.12) },
    { address: '3.5.30.240', port: 443, protocol: 'tcp', host: 'hooks.slack.com', bytes: n(38_000, 11), flows: n(12, 12), lastSeen: at(0.08) },
    { address: '140.82.113.5', port: 443, protocol: 'tcp', host: 'api.github.com', bytes: n(96_000, 13), flows: n(9, 14), lastSeen: at(0.2) },
    { address: '52.46.152.216', port: 443, protocol: 'tcp', host: 'sts.us-east-1.amazonaws.com', bytes: n(14_000, 15), flows: n(6, 16), lastSeen: at(0.3) },
    { address: '52.217.203.1', port: 443, protocol: 'tcp', host: 'airstrip-app-invoices-123456789012.s3.us-east-1.amazonaws.com', bytes: n(2_400_000, 17), flows: n(5, 18), lastSeen: at(0.35) },
    { address: '198.51.100.23', port: 8443, protocol: 'tcp', host: '', bytes: n(7_300, 19), flows: n(2, 20), lastSeen: at(0.7) },
  ]
  return { range, start: new Date(start).toISOString(), end: new Date(end).toISOString(), enabled: true, taskIps: ['10.50.12.41', '10.50.44.7'], hosts, connections }
}

/** Scheduled jobs on echo: a nightly report and a paused sweep. */
export const jobs: CronJob[] = [
  {
    name: 'nightly-report',
    schedule: '0 2 * * *',
    scheduleExpression: 'cron(0 2 * * ? *)',
    scheduleText: 'every day at 02:00 UTC',
    command: 'npm run report',
    timeoutMinutes: 60,
    enabled: true,
    createdBy: 'alex@example.com',
    createdAt: minutesAgo(60 * 24 * 9),
    updatedAt: minutesAgo(60 * 24 * 2),
  },
  {
    name: 'sweep',
    schedule: 'every 15 minutes',
    scheduleExpression: 'rate(15 minutes)',
    scheduleText: 'every 15 minutes',
    command: 'node scripts/sweep.js --dry-run',
    timeoutMinutes: 15,
    enabled: false,
    createdBy: 'sam@example.com',
    createdAt: minutesAgo(60 * 24 * 3),
    updatedAt: minutesAgo(60 * 5),
  },
]

export const jobRuns: CronRun[] = [
  { taskId: '4f1c2a9e8b7d4c6e9a1b2c3d4e5f6a70', job: 'nightly-report', trigger: 'manual', triggeredBy: 'alex@example.com', status: 'running', exitCode: null, reason: '', startedAt: minutesAgo(2), stoppedAt: null },
  { taskId: 'a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4', job: 'nightly-report', trigger: 'schedule', triggeredBy: 'scheduler', status: 'succeeded', exitCode: 0, reason: '', startedAt: minutesAgo(60 * 9 + 12), stoppedAt: minutesAgo(60 * 9 + 8) },
  { taskId: '0c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f', job: 'sweep', trigger: 'schedule', triggeredBy: 'scheduler', status: 'failed', exitCode: 1, reason: 'exited with code 1', startedAt: minutesAgo(60 * 5 + 30), stoppedAt: minutesAgo(60 * 5 + 29) },
  { taskId: 'f0e1d2c3b4a5968778695a4b3c2d1e0f', job: 'nightly-report', trigger: 'schedule', triggeredBy: 'scheduler', status: 'timed_out', exitCode: null, reason: `${meta.platform}: exceeded the job's 60-minute limit`, startedAt: minutesAgo(60 * 33 + 12), stoppedAt: minutesAgo(60 * 32 + 12) },
  { taskId: '1122334455667788990011223344556677'.slice(0, 32), job: 'nightly-report', trigger: 'schedule', triggeredBy: 'scheduler', status: 'succeeded', exitCode: 0, reason: '', startedAt: minutesAgo(60 * 57 + 12), stoppedAt: minutesAgo(60 * 57 + 9) },
]

/** sales-sync's runs: the app is the job, so every run is "run". */
export const salesSyncRuns: CronRun[] = jobRuns.map((r) => ({ ...r, job: 'run' }))

/** What a repository's airstrip.json looks like once the control plane has read it. */
export const repoConfig: RepoConfig = {
  builder: 'buildpacks',
  buildCommand: 'npm run build',
  startCommand: 'npm start',
  healthPath: '/healthz',
  cpu: 512,
  memoryMb: 1024,
  requireSignIn: true,
  database: true,
  storage: true,
  storageRetentionDays: 365,
  jobs: [{ name: 'nightly-report', schedule: '0 2 * * *', command: 'npm run report', timeoutMinutes: 30 }],
  applied: ['builder: buildpacks', 'build command', 'start command', 'health check: /healthz', 'cpu: 512', 'memory: 1024 MB', 'sign-in: true', 'Postgres', 'storage (365 days)', 'job nightly-report'],
  warnings: ['unknown key "colour" in deploy'],
}

// --- GitHub installations, domains, billing ---------------------------------

export const githubStatus: GitHubStatus = {
  appSlug: 'airstrip',
  installUrl: 'https://github.com/apps/airstrip/installations/new',
  installations: [
    { id: 5011, account: 'acme', accountType: 'Organization', repos: 4, installedAt: minutesAgo(60 * 24 * 30), suspended: false },
    { id: 5012, account: 'alexg', accountType: 'User', repos: 1, installedAt: minutesAgo(60 * 24 * 9), suspended: false },
  ],
  claimable: [],
}
/** Installed on GitHub without starting from here, so no workspace has it yet. */
export const githubClaimable: GitHubStatus = {
  ...githubStatus,
  claimable: [{ id: 5013, account: 'acme-labs', accountType: 'Organization', installedAt: minutesAgo(90) }],
}
export const githubNone: GitHubStatus = { ...githubStatus, installations: [], claimable: [] }
/** Nothing installed here yet, but one waiting to be claimed. */
export const githubOnlyClaimable: GitHubStatus = { ...githubNone, claimable: githubClaimable.claimable }

export const domains: Domain[] = [
  {
    domain: 'echo.acme.com',
    status: 'active',
    records: [
      { type: 'CNAME', name: 'echo.acme.com', value: 'echo-7f3k.airstrip.test', purpose: 'route' },
      { type: 'CNAME', name: '_acme-challenge.echo.acme.com', value: '_7c1d2e.acm-validations.aws', purpose: 'certificate' },
    ],
    message: '',
    createdAt: minutesAgo(60 * 24 * 4),
    activatedAt: minutesAgo(60 * 24 * 4 - 40),
  },
  {
    domain: 'status.acme.com',
    status: 'pending',
    records: [
      { type: 'CNAME', name: 'status.acme.com', value: 'echo-7f3k.airstrip.test', purpose: 'route' },
      { type: 'CNAME', name: '_9b2f4a.status.acme.com', value: '_e51c8d.acm-validations.aws', purpose: 'certificate' },
    ],
    message: 'Waiting for the two records below. DNS changes can take up to an hour to show.',
    createdAt: minutesAgo(25),
    activatedAt: null,
  },
  {
    domain: 'old.acme.com',
    status: 'failed',
    records: [
      { type: 'CNAME', name: 'old.acme.com', value: 'echo-7f3k.airstrip.test', purpose: 'route' },
      { type: 'CNAME', name: '_1a2b3c.old.acme.com', value: '_f0e9d8.acm-validations.aws', purpose: 'certificate' },
    ],
    message: 'The certificate request timed out after 72 hours without the validation record. Remove the domain and add it again to retry.',
    createdAt: minutesAgo(60 * 24 * 5),
    activatedAt: null,
  },
]

/** Stripe is set up and the workspace has a card: the normal case. */
export const billing: Billing = {
  configured: true,
  status: 'ok',
  paymentMethod: { brand: 'visa', last4: '4242', expMonth: 8, expYear: 2029 },
  capUSD: 25,
  minimumUSD: 20,
  allowOverages: false,
  usageUSD: 11.4,
  monthToDateUSD: 20,
  publishableKey: 'pk_mock_airstrip',
}
export const billingNoCard: Billing = { ...billing, status: 'no_card', paymentMethod: null, monthToDateUSD: 0 }
export const billingCapped: Billing = { ...billing, status: 'capped', monthToDateUSD: 25 }
export const billingExempt: Billing = { ...billing, status: 'exempt', paymentMethod: null, monthToDateUSD: 3.2 }
/** No Stripe on this control plane: nothing to set up. */
export const billingUnconfigured: Billing = { configured: false, status: 'exempt', paymentMethod: null, capUSD: 0, minimumUSD: 0, monthToDateUSD: 0, publishableKey: '' }

export const inviteInfo: InviteInfo = { workspace: { ...acme, role: 'member' }, email: 'jordan@example.com', role: 'member', invitedBy: 'alex@example.com', expiresAt: invites[0].expiresAt }
