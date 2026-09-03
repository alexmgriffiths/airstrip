// Sample data for Storybook stories. Shaped exactly like the API (docs/API.md)
// and taken from the two apps that actually run on the sandbox, so stories
// show what the platform looks like rather than lorem ipsum.

import type { AllowRule, App, AuditEvent, Deployment, EnvVar, LogLine, Meta, Plan, Repo, User } from './api/types.ts'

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
  stackEvent: '',
  startedAt: minutesAgo(60 * 49),
  finishedAt: minutesAgo(60 * 49 - 4),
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
]

export const echo: App = {
  id: 'a1',
  name: 'echo',
  url: 'https://echo.sandbox.fufild.com',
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

export const apps: App[] = [echo, hello]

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

export const users: User[] = [
  { ...admin, createdAt: minutesAgo(60 * 24 * 9) },
  { ...member, createdAt: minutesAgo(60 * 24 * 6) },
  { id: 'u3', email: 'priya@fufild.com', name: 'Priya Natarajan', role: 'member', createdAt: minutesAgo(60 * 24 * 3), lastSeen: minutesAgo(60 * 24 * 3) },
]
