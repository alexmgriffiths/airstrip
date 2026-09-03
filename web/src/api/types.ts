// Mirrors docs/API.md exactly. Keep the two in sync.

export type Role = 'member' | 'admin'

export type User = {
  id: string
  email: string
  name: string
  role: Role
  createdAt?: string
  lastSeen?: string
}

export type Meta = {
  platform: string
  stage: string
  baseDomain: string
  githubOrg: string
  githubAppConfigured: boolean
  githubInstallUrl: string
  authGating: boolean
  authRedirectUri: string
}

export type Repo = {
  id: number
  fullName: string
  name: string
  private: boolean
  defaultBranch: string
  pushedAt: string
  appName: string | null
  allowed: boolean
}

export type AllowRule = { pattern: string; note: string; addedBy: string; addedAt: string }

/** A member's ask for a repository to be made deployable; one per repo, newest first, gone once a rule covers it. */
export type AllowRequest = { repo: string; by: string; note: string; at: string; count: number }

/** A vulnerability id an admin decided does not block builds, on any app. */
export type ScanAllow = { id: string; note: string; addedBy: string; addedAt: string }

/** One thing the security scan reported about an image, with plain-words advice. */
export type ScanFinding = {
  kind: 'vuln' | 'secret'
  id: string
  package: string
  path: string
  installed: string
  fixed: string
  severity: 'HIGH' | 'CRITICAL' | string
  title: string
  url: string
  line: number
  allowed: boolean
  advice: string
}

export type Builder = 'dockerfile' | 'buildpacks' | 'static'

export type Plan = {
  framework: string
  builder: Builder
  buildCommand: string
  startCommand: string
  outputDir: string
  port: number
  notes: string[]
  headSha: string
  headMessage: string
  /** The repo's runway.json, if it has one: what it set, and what it got wrong. */
  config: RunwayConfig | null
}

export type RunwayConfig = {
  kind?: 'web' | 'job'
  builder?: Builder
  buildCommand?: string
  outputDir?: string
  startCommand?: string
  port?: number
  healthPath?: string
  cpu?: Cpu
  memoryMb?: number
  replicas?: Replicas
  requireSignIn?: boolean
  database?: boolean
  redis?: boolean
  storage?: boolean
  storageRetentionDays?: number
  schedule?: string
  timeoutMinutes?: number
  jobs?: { name: string; schedule: string; command: string; timeoutMinutes?: number }[]
  applied: string[]
  warnings: string[]
}

export type Cpu = 256 | 512 | 1024
export type Replicas = 0 | 1 | 2

export type DeploymentStatus = 'queued' | 'building' | 'deploying' | 'live' | 'failed' | 'superseded'
export type Phase = 'pending' | 'running' | 'succeeded' | 'failed' | 'skipped'
export type Trigger = 'push' | 'manual' | 'rollback'

export type Deployment = {
  id: string
  appId: string
  number: number
  commitSha: string
  commitMessage: string
  trigger: Trigger
  triggeredBy: string
  status: DeploymentStatus
  buildStatus: Phase
  rolloutStatus: Phase
  imageUri: string
  scanPassed: boolean | null
  /** What the scan reported: blocking findings plus any an admin allowed. Empty for a clean scan. */
  scanFindings: ScanFinding[]
  /** One-line plain-words explanation of the scan result; empty when there is nothing to say. */
  scanSummary: string
  stackEvent: string
  startedAt: string
  finishedAt: string | null
}

export type AppStatus = 'new' | 'active' | 'deleting'

export type App = {
  id: string
  name: string
  url: string
  ownerId: string
  ownerEmail: string
  repoId: number
  repoFullName: string
  defaultBranch: string
  rootDir: string
  framework: string
  builder: Builder
  buildCommand: string
  startCommand: string
  outputDir: string
  port: number
  healthPath: string
  cpu: Cpu
  memoryMb: number
  replicas: Replicas
  hasDatabase: boolean
  hasCache: boolean
  requireAuth: boolean
  hasStorage: boolean
  storageRetentionDays: number
  storageBucket?: string
  notify: boolean
  kind: 'web' | 'job'
  /** Job apps only: the schedule, kept as the reserved job "run". */
  job?: CronJob
  /** Settings the repo's runway.json owns and re-applies on every deployment. */
  managedByConfig: string[]
  /** The repo's favicon was stored at the last build; /api/v1/apps/{name}/icon serves it. */
  hasIcon: boolean
  status: AppStatus
  createdAt: string
  updatedAt: string
  latestDeployment: Deployment | null
}

export type CreateApp = {
  name: string
  repoId: number
  rootDir?: string
  builder: Builder
  buildCommand?: string
  startCommand?: string
  outputDir?: string
  port?: number
  healthPath?: string
  cpu?: Cpu
  memoryMb?: number
  replicas?: Replicas
  wantDatabase?: boolean
  requireAuth?: boolean
  kind?: 'web' | 'job'
  schedule?: string
  timeoutMinutes?: number
  wantCache?: boolean
  wantStorage?: boolean
  storageRetentionDays?: number
  jobs?: { name: string; schedule: string; command: string; timeoutMinutes?: number }[]
}

export type UpdateApp = Partial<
  Pick<
    App,
    | 'rootDir'
    | 'builder'
    | 'buildCommand'
    | 'startCommand'
    | 'outputDir'
    | 'port'
    | 'healthPath'
    | 'cpu'
    | 'memoryMb'
    | 'replicas'
    | 'requireAuth'
  >
>

export type EnvVar = { key: string; updatedBy: string; updatedAt: string }

export type LogLine = { ts: string; message: string }
export type LogLines = { lines: LogLine[]; nextSince: string | null }

export type AuditEvent = {
  id: number
  at: string
  actorEmail: string
  action: string
  appName: string | null
  detail: Record<string, unknown>
}

// --- Database tab -----------------------------------------------------------

export type DbColumn = { name: string; type: string; nullable: boolean; primaryKey: boolean }
export type DbTable = { schema: string; name: string; rows: number; sizeBytes: number; columns: DbColumn[] }
export type DbResultColumn = { name: string; type: string }
/** Cells are Postgres text output or null; the type says how to render them. */
export type DbResult = {
  columns: DbResultColumn[]
  rows: (string | null)[][]
  rowCount: number
  truncated: boolean
  command: string
  durationMs: number
}
export type DbRowsPage = { table: DbTable; result: DbResult; offset: number }

// --- Storage tab ------------------------------------------------------------

export type StorageObject = { key: string; size: number; lastModified: string; etag: string; contentType?: string }
export type StorageListing = { bucket: string; prefix: string; prefixes: string[]; objects: StorageObject[]; nextToken: string }
export type Presigned = { url: string; method: 'GET' | 'PUT'; expiresAt: string }

// --- Metrics and notifications ---------------------------------------------

export type MetricRangeName = '1h' | '6h' | '24h' | '7d'
export type MetricPoint = { t: string; v: number }
export type MetricMarker = { number: number; at: string; status: string }
export type MetricsResult = {
  range: MetricRangeName
  periodSeconds: number
  start: string
  end: string
  series: { cpu: MetricPoint[]; memory: MetricPoint[]; requests: MetricPoint[]; errors5xx: MetricPoint[] }
  deployments: MetricMarker[]
}
export type EgressHost = { name: string; queries: number; failed: number; lastSeen: string; addresses: string[] }
export type EgressConnection = { address: string; port: number; protocol: string; host: string; bytes: number; flows: number; lastSeen: string }
export type EgressResult = {
  range: MetricRangeName
  start: string
  end: string
  enabled: boolean
  taskIps: string[]
  hosts: EgressHost[]
  connections: EgressConnection[]
}
export type CronJob = {
  name: string
  schedule: string // as typed: "every 15 minutes", "0 9 * * 1-5", rate(...) or cron(...)
  scheduleExpression: string // EventBridge form
  scheduleText: string // "every weekday at 09:00 UTC"
  command: string
  timeoutMinutes: number
  enabled: boolean
  createdBy: string
  createdAt: string
  updatedAt: string
}
export type CronJobInput = { name?: string; schedule?: string; command?: string; timeoutMinutes?: number; enabled?: boolean }
export type CronRunStatus = 'running' | 'succeeded' | 'failed' | 'timed_out' | 'stopped'
export type CronRun = {
  taskId: string
  job: string
  trigger: 'schedule' | 'manual'
  triggeredBy: string
  status: CronRunStatus
  exitCode: number | null
  reason: string
  startedAt: string
  stoppedAt: string | null
}
export type NotificationsStatus = { slackConfigured: boolean }
