// Mirrors docs/API.md exactly. Keep the two in sync.

export type WorkspaceRole = 'owner' | 'admin' | 'member'

/**
 * What a workspace does about one kind of scan finding: `warn` reports it on
 * the deployment and lets it go live, `block` keeps the deployment off.
 */
export type ScanPolicy = 'warn' | 'block'

/** A workspace as the signed-in person sees it: the one they are in, with their role there. */
export type Workspace = {
  id: string
  slug: string
  name: string
  role: WorkspaceRole
  /** Known vulnerabilities in the app's dependencies and base image. Defaults to `warn`. */
  scanVulnerabilities: ScanPolicy
  /** Credentials found in the repository. Defaults to `block`. */
  scanSecrets: ScanPolicy
  createdAt: string
}

/** The two scan settings, as PATCH /api/v1/workspace takes them. */
export type WorkspaceScanSettings = { scanVulnerabilities?: ScanPolicy; scanSecrets?: ScanPolicy }

/**
 * The signed-in person (GitHub identity). Workspace-level rights come from
 * `workspace.role`; platform-level ones from `operator`.
 */
export type User = {
  id: string
  login: string
  email: string
  name: string
  avatarUrl: string
  operator: boolean
  workspace: Workspace
  /** Feature flags decided for this person and workspace; each key hides a piece of UI when false. Wins over meta.features. */
  features?: Record<string, boolean>
}

export type WorkspaceMember = {
  userId: string
  login: string
  email: string
  name: string
  avatarUrl: string
  role: WorkspaceRole
  joinedAt: string
}

export type Invite = {
  id: string
  email: string
  role: WorkspaceRole
  invitedBy: string
  createdAt: string
  expiresAt: string
  url: string
}

/** What an invite link resolves to before it is accepted (no auth). */
export type InviteInfo = { workspace: Workspace; email: string; role: WorkspaceRole; expiresAt?: string; invitedBy?: string }

/** A person as the operator list shows them: the same identity, no workspace, plus when they were last around. */
export type OperatorUser = {
  id: string
  login: string
  email: string
  name: string
  avatarUrl: string
  operator: boolean
  createdAt?: string
  lastSeen?: string
}

export type OperatorWorkspace = { id: string; slug: string; name: string; members: number; apps: number; createdAt: string; billingExempt: boolean }

// --- GitHub installations, custom domains, billing --------------------------

/** One place the GitHub App is installed: an organization or a personal account. */
export type GitHubInstallation = {
  id: number
  account: string
  accountType: 'Organization' | 'User'
  /** Repositories the installation was granted; the App only sees these. */
  repos: number
  installedAt: string
  suspended: boolean
}

/**
 * An installation of the GitHub App that no workspace has taken yet: someone
 * installed it on GitHub without starting from here. Any admin of a workspace
 * the account reaches can claim it.
 */
export type ClaimableInstallation = {
  id: number
  account: string
  accountType: 'Organization' | 'User'
  installedAt: string
}

export type GitHubStatus = {
  appSlug: string
  /** Where to install the App; "" until the App exists. */
  installUrl: string
  installations: GitHubInstallation[]
  /** Installations waiting to be claimed by a workspace. Empty when there are none. */
  claimable: ClaimableInstallation[]
}

export type DomainStatus = 'pending' | 'issuing' | 'active' | 'failed'

/** A DNS record the owner adds at their registrar for a custom domain. */
export type DomainRecord = { type: 'CNAME'; name: string; value: string; purpose: 'route' | 'certificate' }

export type Domain = {
  domain: string
  status: DomainStatus
  records: DomainRecord[]
  /** Plain words about where it stands; "" when there is nothing to say. */
  message: string
  createdAt: string
  activatedAt: string | null
}

export type BillingStatus = 'ok' | 'no_card' | 'capped' | 'exempt' | 'payment_failed' | 'cancelled' | 'allowance' | 'usage_stale'

export type PaymentMethod = { brand: string; last4: string; expMonth: number; expYear: number }

export type Billing = {
	allowances?: Record<string,number>
	allowOverages?: boolean
	usageUSD?: number
	freshness?: {source: string; observedUntil: string | null; checkedAt: string | null; status: string}[]
  suspendedReason?: string
  collectionEnabled?: boolean
  usage?: { metric: string; quantity: number; amountUSD: number; unpriced: boolean }[]
  invoices?: { id: string; periodStart: string; periodEnd: string; amountCents: number; status: string; hostedURL?: string }[]
  /** False when the platform runs without Stripe: nothing is charged, nothing to set up. */
  configured: boolean
  status: BillingStatus
  paymentMethod: PaymentMethod | null
  capUSD: number
  minimumUSD: number
  monthToDateUSD: number
  publishableKey: string
}

/** Why the control plane refused to create or deploy (a 402). */
export type BillingRefusal = 'no_card' | 'capped' | 'allowance' | 'usage_stale'

/** Standard runs on spot capacity (cheaper, may restart); reliable runs on-demand. */
export type Tier = 'standard' | 'reliable'

/**
 * The most one app on a tier may have. Every ceiling is a hard stop: the
 * control plane refuses more, and the UI stops at it and says what the other
 * tier allows.
 */
export type TierLimits = {
  cpu: Cpu
  memoryMb: number
  replicas: Replicas
  /** Scheduled jobs on one app. */
  jobs: number
  /** Postgres connections the app's database role may hold. */
  dbConnections: number
  dbStorageGb: number
}

export type Meta = {
  /** Lowercase product id: the repo config file is `{platform}.json`, in-container variables are `{PLATFORM}_*`. */
  platform: string
  /** The product's display name; every screen that names the product reads it from here. */
  productName: string
  stage: string
  baseDomain: string
  /** The GitHub App's slug: https://github.com/apps/{githubAppSlug}. */
  githubAppSlug: string
  /** The GitHub App's OAuth client exists, so sign-in works. */
  signInConfigured: boolean
  githubAppConfigured: boolean
  githubInstallUrl: string
  authGating: boolean
  authRedirectUri: string
  /** Feature flags that are the same for everyone (see src/lib/features.ts for the keys). */
  features?: Record<string, boolean>
  /** The control plane accepts spans on POST /otel/v1/traces; the UI loads its tracing SDK only when this is true. */
  telemetry?: boolean
  /** What each tier allows, so the UI can say what moving to the other one would raise. */
  tierLimits?: Record<Tier, TierLimits>
  /** The edge exists: static and serverless runtimes can be chosen. */
  edge?: boolean
}

export type Repo = {
  id: number
  fullName: string
  name: string
  private: boolean
  defaultBranch: string
  pushedAt: string
  appName: string | null
  /** Which GitHub App installation this repository comes through. */
  installationId: number
}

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
  advice: string
}

export type Builder = 'dockerfile' | 'buildpacks' | 'static'

/**
 * How an app is built, deployed and served (docs/adr/0001): static files on
 * the CDN, the framework's functions, or a container. Chosen from the
 * framework; the repo's config file and Settings can override it.
 */
export type Runtime = 'static' | 'serverless' | 'container'

/** One runtime as the wizard and Settings offer it: whether this app can run as it, and if not, why. */
export type RuntimeChoice = { runtime: Runtime; label: string; ok: boolean; reason?: string }

/** How a static site's paths resolve: spa sends extensionless paths to index.html; pages maps /about to /about/index.html. */
export type StaticMode = 'spa' | 'pages' | ''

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
  /** The repo's `{platform}.json`, if it has one: what it set, and what it got wrong. */
  config: RepoConfig | null
  /** How the repository deploys, and why, in plain words. */
  runtime: Runtime
  runtimeReason: string
  staticMode: StaticMode
  adapter: '' | 'opennext' | 'nitro'
  /** Every runtime, with whether this repository can run as it. */
  runtimes: RuntimeChoice[]
}

/** The repository's config file (`{platform}.json`) as the control plane read it. */
export type RepoConfig = {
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
  runtime?: Runtime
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
  /** What the scan reported. Empty for a clean scan. */
  scanFindings: ScanFinding[]
  /** One-line plain-words explanation of the scan result; empty when there is nothing to say. */
  scanSummary: string
  /** Which policy kept this deployment off; empty when nothing blocked it. */
  scanBlocked: 'vulnerabilities' | 'secrets' | ''
  stackEvent: string
  startedAt: string
  finishedAt: string | null
  /** Where a static or serverless build's files are; "" for a container, whose imageUri is the artifact. */
  artifact: string
  /** One line about the deployment: what the build produced, or that it moved the app to a container and why. */
  note: string
}

export type AppStatus = 'new' | 'active' | 'deleting'

export type App = {
  id: string
  /** Display name; unique within the workspace and used in routes (/apps/:name). */
  name: string
  /** Infrastructure name, e.g. "api-7f3k"; the address is built from it. */
  slug: string
  workspaceId: string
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
  tier: Tier
  kind: 'web' | 'job'
  /** Job apps only: the schedule, kept as the reserved job "run". */
  job?: CronJob
  /** Settings the repo's config file owns and re-applies on every deployment. */
  managedByConfig: string[]
  /** The repo's favicon was stored at the last build; /api/v1/apps/{name}/icon serves it. */
  hasIcon: boolean
  /** The ceilings of this app's tier: what it may be raised to without changing tier. */
  limits: TierLimits
  /** How the app runs, and what its repository fits (see docs/adr/0001). */
  runtime: Runtime
  runtimeLabel: string
  detectedRuntime: Runtime | ''
  runtimeReason: string
  /** A banner the owner has not dismissed: a deployment moved the app to a container. "" when none. */
  runtimeNotice: string
  runtimeNoticeAt: string | null
  staticMode: StaticMode
  runtimes: RuntimeChoice[]
  status: AppStatus
  createdAt: string
  updatedAt: string
  latestDeployment: Deployment | null
  /** Present when hasDatabase: what the database comes with and how it is doing. */
  database?: DatabaseInfo
}

export type DatabaseState = 'ok' | 'notice' | 'cooldown' | 'suspended'

/** Durations and sizes are Postgres settings as strings: "30s", "60s", "5s", "8MB", "512MB". */
export type DatabaseLimits = {
  connections: number
  storageGb: number
  statementTimeout: string
  idleTransaction: string
  lockTimeout: string
  workMem: string
  tempDisk: string
}

export type DatabaseInfo = {
  limits: DatabaseLimits
  state: DatabaseState
  /** Writes fail because the database is at its storage limit. */
  readOnly: boolean
  /** When a cooldown ends; null otherwise. */
  until: string | null
  /** Plain-words explanation of a notice, cooldown or suspension; empty when ok. */
  reason: string
  sizeBytes: number
  measuredAt: string | null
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
  tier?: Tier
  wantDatabase?: boolean
  requireAuth?: boolean
  kind?: 'web' | 'job'
  schedule?: string
  timeoutMinutes?: number
  wantCache?: boolean
  wantStorage?: boolean
  storageRetentionDays?: number
  jobs?: { name: string; schedule: string; command: string; timeoutMinutes?: number }[]
  runtime?: Runtime
  staticMode?: StaticMode
  detectedRuntime?: Runtime
  runtimeReason?: string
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
    | 'tier'
    | 'runtime'
    | 'staticMode'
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
  /** Which series exist: every runtime has requests, errors5xx and latency (ms); a container adds cpu and memory (percent), serverless adds concurrency, static adds bytes and cacheHits. */
  runtime: Runtime
  series: { requests: MetricPoint[]; errors5xx: MetricPoint[]; latency: MetricPoint[]; cpu?: MetricPoint[]; memory?: MetricPoint[]; concurrency?: MetricPoint[]; bytes?: MetricPoint[]; cacheHits?: MetricPoint[] }
  deployments: MetricMarker[]
}
export type EgressHost = { name: string; queries: number; failed: number; lastSeen: string; addresses: string[] }
export type EgressConnection = { address: string; port: number; protocol: string; host: string; bytes: number; flows: number; lastSeen: string }
export type EgressResult = {
  range: MetricRangeName
  start: string
  end: string
  enabled: boolean
  /** Why there is nothing to show, when the app runs nothing (a static site). */
  note?: string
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

// --- Operator: the database server every app's Postgres lives on ------------

export type OperatorDatabaseApp = {
  /** Keyed by slug across workspaces; `name` is for display. */
  slug: string
  name: string
  ownerEmail: string
  backends: number
  limit: number
  /** This app's share of the server's active time, 0–1. */
  activeShare: number
  sizeBytes: number
  state: DatabaseState
  readOnly: boolean
  until: string | null
  incidents24h: number
}

export type OperatorDatabase = {
  enabled: boolean
  instance: {
    maxConnections: number
    connections: number
    cpuPercent: number | null
    storageBytes: number
    allocatedBytes: number | null
    sampledAt: string | null
  }
  apps: OperatorDatabaseApp[]
}

export type OperatorDatabaseAction = 'lift' | 'cooldown' | 'suspend'
