// Sample data for Storybook stories. Shaped exactly like the API (docs/API.md)
// and taken from the two apps that actually run on the sandbox, so stories
// show what the platform looks like rather than lorem ipsum.

import type { AllowRequest, AllowRule, App, AuditEvent, CronJob, CronRun, DbResult, DbTable, Deployment, EgressConnection, EgressHost, EgressResult, EnvVar, LogLine, Meta, MetricRangeName, MetricsResult, Plan, Repo, RunwayConfig, ScanAllow, ScanFinding, StorageObject, User } from './api/types.ts'

const minutesAgo = (m: number) => new Date(Date.now() - m * 60_000).toISOString()

export const meta: Meta = {
  platform: 'runway',
  stage: 'sandbox',
  baseDomain: 'sandbox.fufild.com',
  githubOrg: 'fufild',
  githubAppConfigured: true,
  githubInstallUrl: 'https://github.com/apps/runway-sandbox/installations/new',
  authGating: true,
  authRedirectUri: 'https://dex.sandbox.fufild.com/callback',
}

export const admin: User = { id: 'u1', email: 'alex@fufild.com', name: 'Alex Griffiths', role: 'admin', lastSeen: minutesAgo(3) }
export const member: User = { id: 'u2', email: 'sam@fufild.com', name: 'Sam Okafor', role: 'member', lastSeen: minutesAgo(60 * 26) }

function deployment(partial: Partial<Deployment> & Pick<Deployment, 'number' | 'status'>): Deployment {
  const done = partial.status === 'live' || partial.status === 'superseded'
  return {
    id: `d${partial.number}`,
    appId: 'a1',
    commitSha: '35d0dee0c6f2a1b9e4d7c3f8a2b1c0d9e8f7a6b5',
    commitMessage: 'Resync Dex periodic to recover from reboot',
    trigger: 'push',
    triggeredBy: 'github',
    buildStatus: done ? 'succeeded' : 'pending',
    rolloutStatus: done ? 'succeeded' : 'pending',
    imageUri: done ? '416417338600.dkr.ecr.us-east-1.amazonaws.com/runway/echo@sha256:9f3c…' : '',
    scanPassed: done ? true : null,
    scanFindings: [],
    scanSummary: '',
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
  imageUri: '416417338600.dkr.ecr.us-east-1.amazonaws.com/runway/echo@sha256:1a2b…',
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
    allowed: false,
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
    allowed: false,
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
    allowed: false,
    advice:
      'An AWS Access Key ID is checked into workspace/.env.production (line 3). Remove it from the repository, rotate it, and put the value under Settings → Variables instead; the app reads it as an environment variable.',
  },
  {
    kind: 'vuln',
    id: 'CVE-2026-1111',
    package: 'libssl3t64',
    path: 'heroku/run:24 (ubuntu 24.04)',
    installed: '3.0.13-0ubuntu3.4',
    fixed: '3.0.13-0ubuntu3.5',
    severity: 'HIGH',
    title: 'openssl: timing side channel in RSA decryption',
    url: 'https://avd.aquasec.com/nvd/cve-2026-1111',
    line: 0,
    allowed: true,
    advice: 'Allowed by an admin, so it did not block this build. The fix is still to update libssl3t64 to 3.0.13-0ubuntu3.5 or later.',
  },
]

export const scanFailedDeployment = deployment({
  number: 12,
  status: 'failed',
  commitSha: 'c31c0231e4d5f6a7b8c9d0e1f2a3b4c5d6e7f8a9',
  commitMessage: 'Replace Cognito with Dex',
  trigger: 'manual',
  triggeredBy: 'alex@fufild.com',
  buildStatus: 'failed',
  rolloutStatus: 'skipped',
  scanPassed: false,
  scanFindings,
  scanSummary:
    "The security scan blocked this build: 1 secret in the app's files and 2 known vulnerabilities in the app's dependencies with a fix available. Each one below says what to update. (1 other finding allowed by an admin and not counted.)",
  stackEvent:
    "The security scan blocked this build: 1 secret in the app's files and 2 known vulnerabilities in the app's dependencies with a fix available. Each one below says what to update. (1 other finding allowed by an admin and not counted.)",
  startedAt: minutesAgo(60 * 49),
  finishedAt: minutesAgo(60 * 49 - 4),
})

/** A clean build that still carries an allowed finding, so the exception stays visible. */
export const allowedScanDeployment = deployment({
  number: 9,
  status: 'superseded',
  commitSha: 'e4b1c9d2a3f4e5d6c7b8a9f0e1d2c3b4a5f6e7d8',
  commitMessage: 'Bump base image',
  scanFindings: [scanFindings[3]],
  scanSummary: 'Security scan passed. 1 finding allowed by an admin and reported below.',
  startedAt: minutesAgo(60 * 80),
  finishedAt: minutesAgo(60 * 80 - 3),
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
  imageUri: '416417338600.dkr.ecr.us-east-1.amazonaws.com/runway/echo@sha256:77aa…',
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
    triggeredBy: 'alex@fufild.com',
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
    triggeredBy: 'alex@fufild.com',
    startedAt: minutesAgo(60 * 70),
    finishedAt: minutesAgo(60 * 70 - 2),
  }),
  allowedScanDeployment,
  pushFailedDeployment,
]

export const echo: App = {
  id: 'a1',
  name: 'echo',
  url: 'https://echo.sandbox.fufild.com',
  kind: 'web',
  managedByConfig: [],
  hasIcon: false,
  ownerId: 'u1',
  ownerEmail: 'alex@fufild.com',
  repoId: 101,
  repoFullName: 'fufild/sandbox-echo',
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
  notify: true,
  status: 'active',
  createdAt: minutesAgo(60 * 24 * 6),
  updatedAt: minutesAgo(122),
  latestDeployment: liveDeployment,
}

export const echoBuilding: App = { ...echo, latestDeployment: buildingDeployment }
export const echoFailed: App = { ...echo, latestDeployment: rolloutFailedDeployment }

export const hello: App = {
  ...echo,
  id: 'a2',
  name: 'sandbox-hello',
  url: 'https://sandbox-hello.sandbox.fufild.com',
  ownerId: 'u2',
  ownerEmail: 'sam@fufild.com',
  repoId: 102,
  repoFullName: 'fufild/sandbox-hello',
  framework: 'static',
  builder: 'static',
  buildCommand: '',
  startCommand: '',
  outputDir: 'public',
  hasDatabase: false,
  requireAuth: false,
  updatedAt: minutesAgo(60 * 24 * 6),
  latestDeployment: deployment({
    number: 1,
    status: 'live',
    commitSha: 'e2f7c1a9b3d5e7f9a1b3c5d7e9f1a3b5c7d9e1f3',
    commitMessage: 'Initial commit',
    startedAt: minutesAgo(60 * 24 * 6),
    finishedAt: minutesAgo(60 * 24 * 6 - 2),
  }),
}

/** A web app someone stopped from Settings → Size: last deploy live, 0 instances. */
export const echoPaused: App = { ...echo, replicas: 0 }

/** A job app: no address, its command runs every night. */
export const salesSync: App = {
  ...echo,
  id: 'a3',
  name: 'sales-sync',
  url: '',
  repoId: 3,
  repoFullName: 'fufild/sales-sync',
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
    createdBy: 'alex@fufild.com',
    createdAt: minutesAgo(60 * 24 * 12),
    updatedAt: minutesAgo(60 * 24 * 3),
  },
  latestDeployment: { ...liveDeployment, id: 'd4', appId: 'a3', number: 4, commitMessage: 'Fix date parsing for month boundaries' },
}

export const apps: App[] = [echo, hello, salesSync]


export const envVars: EnvVar[] = [
  { key: 'DATABASE_URL', updatedBy: 'runway', updatedAt: minutesAgo(60 * 24 * 6) },
  { key: 'GOOGLE_CLIENT_ID', updatedBy: 'alex@fufild.com', updatedAt: minutesAgo(60 * 24 * 2) },
  { key: 'NEXTAUTH_SECRET', updatedBy: 'alex@fufild.com', updatedAt: minutesAgo(60 * 24 * 2) },
]

export const runtimeLogs: LogLine[] = [
  { ts: minutesAgo(9), message: '  ▲ Next.js 15.4.2' },
  { ts: minutesAgo(9), message: '  - Local:        http://0.0.0.0:8080' },
  { ts: minutesAgo(9), message: ' ✓ Ready in 812ms' },
  { ts: minutesAgo(7), message: ' GET / 200 in 41ms' },
  { ts: minutesAgo(7), message: ' GET /api/session 200 in 9ms' },
  { ts: minutesAgo(4), message: "prisma:error Can't reach database server at `runway-sandbox-data.cluster-c1.us-east-1.rds.amazonaws.com:5432`" },
  { ts: minutesAgo(4), message: ' GET /api/items 500 in 2011ms' },
  { ts: minutesAgo(2), message: ' GET /api/items 200 in 38ms' },
]

export const buildLogs: LogLine[] = [
  { ts: minutesAgo(3), message: '[Container] Cloning fufild/sandbox-echo@a91c2ef' },
  { ts: minutesAgo(3), message: '[Container] pack build 416417338600.dkr.ecr.us-east-1.amazonaws.com/runway/echo:a91c2ef --builder heroku/builder:24' },
  { ts: minutesAgo(2), message: '===> DETECTING' },
  { ts: minutesAgo(2), message: 'heroku/nodejs-engine 4.1.0' },
  { ts: minutesAgo(2), message: 'heroku/nodejs-npm-install 4.1.0' },
  { ts: minutesAgo(2), message: '===> BUILDING' },
  { ts: minutesAgo(1), message: '[Installing Node.js distribution] Node.js version 22.11.0 (from package.json engines)' },
  { ts: minutesAgo(1), message: '[Installing node modules] Running npm ci' },
]

export const repos: Repo[] = [
  { id: 101, fullName: 'fufild/sandbox-echo', name: 'sandbox-echo', private: true, defaultBranch: 'main', pushedAt: minutesAgo(125), appName: 'echo', allowed: true },
  { id: 103, fullName: 'fufild/sandbox-invoices', name: 'sandbox-invoices', private: true, defaultBranch: 'main', pushedAt: minutesAgo(60 * 5), appName: null, allowed: true },
  { id: 102, fullName: 'fufild/sandbox-hello', name: 'sandbox-hello', private: false, defaultBranch: 'main', pushedAt: minutesAgo(60 * 24 * 6), appName: 'sandbox-hello', allowed: true },
  { id: 104, fullName: 'fufild/portal', name: 'portal', private: true, defaultBranch: 'main', pushedAt: minutesAgo(30), appName: null, allowed: false },
  { id: 105, fullName: 'fufild/bff', name: 'bff', private: true, defaultBranch: 'develop', pushedAt: minutesAgo(60 * 3), appName: null, allowed: false },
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
}

export const audit: AuditEvent[] = [
  { id: 9, at: minutesAgo(1), actorEmail: 'github', action: 'deployment.started', appName: 'echo', detail: { number: 15, trigger: 'push' } },
  { id: 8, at: minutesAgo(122), actorEmail: 'github', action: 'deployment.live', appName: 'echo', detail: { number: 14 } },
  { id: 7, at: minutesAgo(60 * 24 * 2), actorEmail: 'alex@fufild.com', action: 'env.set', appName: 'echo', detail: { keys: ['GOOGLE_CLIENT_ID', 'NEXTAUTH_SECRET'] } },
  { id: 6, at: minutesAgo(60 * 26), actorEmail: 'alex@fufild.com', action: 'app.updated', appName: 'echo', detail: { requireAuth: true } },
  { id: 5, at: minutesAgo(60 * 49), actorEmail: 'alex@fufild.com', action: 'deployment.failed', appName: 'echo', detail: { number: 12, reason: 'scan' } },
  { id: 4, at: minutesAgo(60 * 24 * 6), actorEmail: 'sam@fufild.com', action: 'app.created', appName: 'sandbox-hello', detail: { repo: 'fufild/sandbox-hello' } },
  { id: 3, at: minutesAgo(60 * 24 * 6), actorEmail: 'alex@fufild.com', action: 'database.provisioned', appName: 'echo', detail: {} },
  { id: 2, at: minutesAgo(60 * 24 * 6), actorEmail: 'alex@fufild.com', action: 'app.created', appName: 'echo', detail: { repo: 'fufild/sandbox-echo' } },
  { id: 1, at: minutesAgo(60 * 24 * 7), actorEmail: 'alex@fufild.com', action: 'allowlist.added', appName: null, detail: { pattern: 'sandbox-*' } },
]

export const allowlist: AllowRule[] = [
  { pattern: 'sandbox-*', note: 'Anything prefixed sandbox- is fair game', addedBy: 'alex@fufild.com', addedAt: minutesAgo(60 * 24 * 7) },
  { pattern: 'fufild/echo', note: 'Demo app', addedBy: 'alex@fufild.com', addedAt: minutesAgo(60 * 24 * 6) },
]

export const allowRequests: AllowRequest[] = [
  { repo: 'fufild/portal', by: 'sam@fufild.com', note: 'Customer portal prototype for the Q4 review', at: minutesAgo(40), count: 2 },
  { repo: 'fufild/bff', by: 'priya@fufild.com', note: '', at: minutesAgo(60 * 30), count: 1 },
]

export const scanAllowlist: ScanAllow[] = [
  { id: 'CVE-2026-1111', note: 'openssl in the heroku run image; not reachable from a web app, fix due in the next base image', addedBy: 'alex@fufild.com', addedAt: minutesAgo(60 * 5) },
]

export const users: User[] = [
  { ...admin, createdAt: minutesAgo(60 * 24 * 9) },
  { ...member, createdAt: minutesAgo(60 * 24 * 6) },
  { id: 'u3', email: 'priya@fufild.com', name: 'Priya Natarajan', role: 'member', createdAt: minutesAgo(60 * 24 * 3), lastSeen: minutesAgo(60 * 24 * 3) },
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
      j === 3 ? `test+${n}@fufild.com` : `${(names[j] ?? 'x').split(' ')[0].toLowerCase()}${n % 7 === 0 ? n : ''}@fufild.com`,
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
    ['alex@fufild.com', '412'],
    ['sam@fufild.com', '96'],
    ['priya@fufild.com', '3'],
  ],
  rowCount: 3,
  truncated: false,
  command: 'SELECT',
  durationMs: 12,
}

// --- Storage tab ------------------------------------------------------------

export const storageBucket = 'runway-app-echo-416417338600'

export const storageObjects: StorageObject[] = [
  { key: 'uploads/logo-fufild.png', size: 49_357, lastModified: minutesAgo(120), etag: '9f3c1a', contentType: 'image/png' },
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
    series: {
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
    { name: 'runway-app-invoices-416417338600.s3.us-east-1.amazonaws.com', queries: n(5, 5), failed: 0, lastSeen: at(0.35), addresses: ['52.217.203.1'] },
    { name: 'metrics.example-analytics.io', queries: n(3, 6), failed: n(3, 6), lastSeen: at(0.5), addresses: [] },
  ]
  const connections: EgressConnection[] = [
    { address: '104.18.32.47', port: 443, protocol: 'tcp', host: 'api.openai.com', bytes: n(1_850_000, 7), flows: n(38, 8), lastSeen: at(0.01) },
    { address: '172.64.155.209', port: 443, protocol: 'tcp', host: 'api.openai.com', bytes: n(420_000, 9), flows: n(11, 10), lastSeen: at(0.12) },
    { address: '3.5.30.240', port: 443, protocol: 'tcp', host: 'hooks.slack.com', bytes: n(38_000, 11), flows: n(12, 12), lastSeen: at(0.08) },
    { address: '140.82.113.5', port: 443, protocol: 'tcp', host: 'api.github.com', bytes: n(96_000, 13), flows: n(9, 14), lastSeen: at(0.2) },
    { address: '52.46.152.216', port: 443, protocol: 'tcp', host: 'sts.us-east-1.amazonaws.com', bytes: n(14_000, 15), flows: n(6, 16), lastSeen: at(0.3) },
    { address: '52.217.203.1', port: 443, protocol: 'tcp', host: 'runway-app-invoices-416417338600.s3.us-east-1.amazonaws.com', bytes: n(2_400_000, 17), flows: n(5, 18), lastSeen: at(0.35) },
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
    createdBy: 'alex@fufild.com',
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
    createdBy: 'sam@fufild.com',
    createdAt: minutesAgo(60 * 24 * 3),
    updatedAt: minutesAgo(60 * 5),
  },
]

export const jobRuns: CronRun[] = [
  { taskId: '4f1c2a9e8b7d4c6e9a1b2c3d4e5f6a70', job: 'nightly-report', trigger: 'manual', triggeredBy: 'alex@fufild.com', status: 'running', exitCode: null, reason: '', startedAt: minutesAgo(2), stoppedAt: null },
  { taskId: 'a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4', job: 'nightly-report', trigger: 'schedule', triggeredBy: 'scheduler', status: 'succeeded', exitCode: 0, reason: '', startedAt: minutesAgo(60 * 9 + 12), stoppedAt: minutesAgo(60 * 9 + 8) },
  { taskId: '0c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f', job: 'sweep', trigger: 'schedule', triggeredBy: 'scheduler', status: 'failed', exitCode: 1, reason: 'exited with code 1', startedAt: minutesAgo(60 * 5 + 30), stoppedAt: minutesAgo(60 * 5 + 29) },
  { taskId: 'f0e1d2c3b4a5968778695a4b3c2d1e0f', job: 'nightly-report', trigger: 'schedule', triggeredBy: 'scheduler', status: 'timed_out', exitCode: null, reason: "runway: exceeded the job's 60-minute limit", startedAt: minutesAgo(60 * 33 + 12), stoppedAt: minutesAgo(60 * 32 + 12) },
  { taskId: '1122334455667788990011223344556677'.slice(0, 32), job: 'nightly-report', trigger: 'schedule', triggeredBy: 'scheduler', status: 'succeeded', exitCode: 0, reason: '', startedAt: minutesAgo(60 * 57 + 12), stoppedAt: minutesAgo(60 * 57 + 9) },
]

/** sales-sync's runs: the app is the job, so every run is "run". */
export const salesSyncRuns: CronRun[] = jobRuns.map((r) => ({ ...r, job: 'run' }))

/** What a repository's runway.json looks like once the control plane has read it. */
export const runwayConfig: RunwayConfig = {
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
