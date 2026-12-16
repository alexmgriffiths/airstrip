import type {
  App,
  AuditEvent,
  Billing,
  Domain,
  GitHubStatus,
  CreateApp,
  CronJob,
  CronJobInput,
  CronRun,
  DbResult,
  DbRowsPage,
  DbTable,
  Deployment,
  EnvVar,
  Invite,
  InviteInfo,
  LogLines,
  Meta,
  MetricRangeName,
  EgressResult,
  MetricsResult,
  NotificationsStatus,
  OperatorDatabase,
  OperatorDatabaseAction,
  OperatorUser,
  OperatorWorkspace,
  Plan,
  Presigned,
  Repo,
  StorageListing,
  StorageObject,
  UpdateApp,
  User,
  Workspace,
  WorkspaceMember,
  WorkspaceRole,
  WorkspaceScanSettings,
} from './types'

export class ApiError extends Error {
  status: number
  /** The whole error body, for responses that say more than `error` (a 402's `reason`, a 409's `apps`). */
  data: Record<string, unknown>
  /** The `X-Trace-Id` the control plane answered with: the trace this request is in, quotable to support. */
  traceId: string | null
  constructor(status: number, message: string, data: Record<string, unknown> = {}, traceId: string | null = null) {
    super(message)
    this.status = status
    this.data = data
    this.traceId = traceId
  }
  /** A 402's reason: no card on file, or the spending cap reached. */
  get billingReason(): 'no_card' | 'capped' | null {
    const r = this.data.reason
    return this.status === 402 && (r === 'no_card' || r === 'capped') ? r : null
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }
  if (!res.ok) {
    const msg =
      data && typeof data === 'object' && 'error' in data && typeof (data as { error: unknown }).error === 'string'
        ? (data as { error: string }).error
        : res.statusText || `Request failed (${res.status})`
    throw new ApiError(res.status, msg, data && typeof data === 'object' ? (data as Record<string, unknown>) : {}, res.headers.get('X-Trace-Id'))
  }
  return data as T
}

export type Failure = { text: string; reference?: string }

/**
 * What to tell a person about an error: the API's words, with the trace id
 * as a reference, when it answered; `fallback` when nothing did. Toasts and
 * error notes take the result as is.
 */
export function failure(e: unknown, fallback: string): Failure {
  return e instanceof ApiError ? { text: e.message, reference: e.traceId ?? undefined } : { text: fallback }
}

const q = (params: Record<string, string | number | null | undefined>) => {
  const s = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== null && v !== '') s.set(k, String(v))
  const out = s.toString()
  return out ? `?${out}` : ''
}

const enc = encodeURIComponent

export const api = {
  meta: () => request<Meta>('GET', '/api/v1/meta'),
  me: () => request<User>('GET', '/api/v1/me'),
  /**
   * Close the account for good. 409 with `data.workspaces` when the caller is
   * the only owner of workspaces that still have apps.
   */
  closeAccount: () => request<void>('DELETE', '/api/v1/me'),
  logout: () => request<void>('POST', '/auth/logout'),

  // ---- workspaces: the one you are in, and the others you belong to
  workspaces: () => request<Workspace[]>('GET', '/api/v1/workspaces'),
  createWorkspace: (name: string) => request<Workspace>('POST', '/api/v1/workspaces', { name }),
  switchWorkspace: (id: string) => request<User>('PUT', '/api/v1/me/workspace', { id }),
  renameWorkspace: (name: string) => request<Workspace>('PATCH', '/api/v1/workspace', { name }),
  /** What the workspace does about vulnerabilities and secrets. Owners and admins only. */
  setWorkspaceScanPolicy: (body: WorkspaceScanSettings) => request<Workspace>('PATCH', '/api/v1/workspace', body),
  /** Owners only. 409 with the reason when the workspace still has apps. */
  deleteWorkspace: () => request<void>('DELETE', '/api/v1/workspace'),
  // next is where GitHub sends the person after they install, so a flow that
  // starts in onboarding returns to onboarding rather than to settings.
  workspaceGithub: (next?: string) =>
    request<GitHubStatus>('GET', '/api/v1/workspace/github' + (next ? `?next=${encodeURIComponent(next)}` : '')),
  /** 409 with `data.apps` when apps still deploy through it. */
  detachGithub: (id: number) => request<void>('DELETE', `/api/v1/workspace/github/${id}`),
  /** Take an installation that was made on GitHub without starting from here. */
  claimGithub: (id: number) => request<void>('POST', `/api/v1/workspace/github/${id}/claim`),
  billing: () => request<Billing>('GET', '/api/v1/workspace/billing'),
  billingSetupIntent: () => request<{ clientSecret: string }>('POST', '/api/v1/workspace/billing/setup-intent'),
  billingPaymentMethod: (paymentMethodId: string) => request<Billing>('POST', '/api/v1/workspace/billing/payment-method', { paymentMethodId }),
  resumeBilling: () => request<Billing>('POST', '/api/v1/workspace/billing/resume'),
  cancelBilling: () => request<Billing>('POST', '/api/v1/workspace/billing/cancel'),
  setBillingCap: (capUSD: number) => request<Billing>('PUT', '/api/v1/workspace/billing/cap', { capUSD }),
  setBillingOverages: (allowOverages: boolean) => request<Billing>('PUT', '/api/v1/workspace/billing/overages', { allowOverages }),
  workspaceMembers: () => request<WorkspaceMember[]>('GET', '/api/v1/workspace/members'),
  setMemberRole: (userId: string, role: WorkspaceRole) =>
    request<WorkspaceMember>('PATCH', `/api/v1/workspace/members/${enc(userId)}`, { role }),
  removeMember: (userId: string) => request<void>('DELETE', `/api/v1/workspace/members/${enc(userId)}`),
  invites: () => request<Invite[]>('GET', '/api/v1/workspace/invites'),
  createInvite: (email: string, role: WorkspaceRole) => request<Invite>('POST', '/api/v1/workspace/invites', { email, role }),
  revokeInvite: (id: string) => request<void>('DELETE', `/api/v1/workspace/invites/${enc(id)}`),
  /** No auth: what an invite link is for, shown before sign-in. */
  inviteInfo: (token: string) => request<InviteInfo>('GET', `/api/v1/invites/${enc(token)}`),
  acceptInvite: (token: string) => request<Workspace>('POST', `/api/v1/invites/${enc(token)}/accept`),

  repos: () => request<Repo[]>('GET', '/api/v1/repos'),
  plan: (repoId: number, rootDir?: string) => request<Plan>('GET', `/api/v1/repos/${repoId}/plan${q({ rootDir })}`),

  apps: () => request<App[]>('GET', '/api/v1/apps'),
  createApp: (body: CreateApp) => request<App>('POST', '/api/v1/apps', body),
  app: (name: string) => request<App>('GET', `/api/v1/apps/${enc(name)}`),
  updateApp: (name: string, body: UpdateApp) => request<App>('PATCH', `/api/v1/apps/${enc(name)}`, body),
  deleteApp: (name: string) => request<void>('DELETE', `/api/v1/apps/${enc(name)}`),
  dismissRuntimeNotice: (name: string) => request<App>('POST', `/api/v1/apps/${enc(name)}/runtime-notice/dismiss`),

  deploy: (name: string) => request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deploy`),
  deployments: (name: string) => request<Deployment[]>('GET', `/api/v1/apps/${enc(name)}/deployments`),
  deployment: (name: string, n: number) => request<Deployment>('GET', `/api/v1/apps/${enc(name)}/deployments/${n}`),
  rollback: (name: string, n: number) =>
    request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deployments/${n}/rollback`),
  cancelDeployment: (name: string, n: number) =>
    request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deployments/${n}/cancel`),
  /**
   * Deploy a build the security scan kept off anyway, as a new deployment.
   * 403 for a member, 409 when that deployment was not blocked by a scan.
   */
  overrideDeployment: (name: string, n: number) =>
    request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deployments/${n}/override`),
  buildLogs: (name: string, n: number) => request<LogLines>('GET', `/api/v1/apps/${enc(name)}/deployments/${n}/logs`),
  logs: (name: string, since?: string | null, limit = 200, task?: string | null) =>
    request<LogLines>('GET', `/api/v1/apps/${enc(name)}/logs${q({ limit, since, task })}`),

  env: (name: string) => request<EnvVar[]>('GET', `/api/v1/apps/${enc(name)}/env`),
  setEnv: (name: string, vars: Record<string, string>) =>
    request<EnvVar[]>('PUT', `/api/v1/apps/${enc(name)}/env`, { vars }),
  deleteEnv: (name: string, key: string) => request<void>('DELETE', `/api/v1/apps/${enc(name)}/env/${enc(key)}`),

  /**
   * Lift a cooldown or a suspension yourself. Workspace admins only; 429 with
   * `data.retryAfter` when it was already used in the last 24 hours.
   */
  resumeDatabase: (name: string) => request<void>('POST', `/api/v1/apps/${enc(name)}/database/resume`),
  provisionDatabase: (name: string) =>
    request<{ provisioned: boolean }>('POST', `/api/v1/apps/${enc(name)}/database`),
  enableStorage: (name: string, retentionDays: number) =>
    request<App>('POST', `/api/v1/apps/${enc(name)}/storage`, { retentionDays }),
  disableStorage: (name: string) => request<App>('DELETE', `/api/v1/apps/${enc(name)}/storage`),
  enableCache: (name: string) => request<App>('POST', `/api/v1/apps/${enc(name)}/cache`),
  disableCache: (name: string) => request<App>('DELETE', `/api/v1/apps/${enc(name)}/cache`),
  jobs: (name: string) => request<CronJob[]>('GET', `/api/v1/apps/${enc(name)}/jobs`),
  createJob: (name: string, body: CronJobInput) => request<CronJob>('POST', `/api/v1/apps/${enc(name)}/jobs`, body),
  updateJob: (name: string, job: string, body: CronJobInput) => request<CronJob>('PATCH', `/api/v1/apps/${enc(name)}/jobs/${enc(job)}`, body),
  deleteJob: (name: string, job: string) => request<void>('DELETE', `/api/v1/apps/${enc(name)}/jobs/${enc(job)}`),
  runJob: (name: string, job: string) => request<CronRun>('POST', `/api/v1/apps/${enc(name)}/jobs/${enc(job)}/run`),
  jobRuns: (name: string, limit = 50) => request<CronRun[]>('GET', `/api/v1/apps/${enc(name)}/jobs/runs${q({ limit })}`),
  appAudit: (name: string) => request<AuditEvent[]>('GET', `/api/v1/apps/${enc(name)}/audit`),
  metrics: (name: string, range: MetricRangeName) => request<MetricsResult>('GET', `/api/v1/apps/${enc(name)}/metrics${q({ range })}`),
  egress: (name: string, range: MetricRangeName) => request<EgressResult>('GET', `/api/v1/apps/${enc(name)}/egress${q({ range })}`),
  setNotify: (name: string, on: boolean) => request<App>('PUT', `/api/v1/apps/${enc(name)}/notify`, { on }),
  workspaceNotifications: () => request<NotificationsStatus>('GET', '/api/v1/workspace/notifications'),
  workspaceSetSlack: (webhookUrl: string) => request<NotificationsStatus>('PUT', '/api/v1/workspace/notifications/slack', { webhookUrl }),
  workspaceTestSlack: () => request<void>('POST', '/api/v1/workspace/notifications/slack/test'),
  domains: (name: string) => request<Domain[]>('GET', `/api/v1/apps/${enc(name)}/domains`),
  addDomain: (name: string, domain: string) => request<Domain>('POST', `/api/v1/apps/${enc(name)}/domains`, { domain }),
  removeDomain: (name: string, domain: string) => request<void>('DELETE', `/api/v1/apps/${enc(name)}/domains/${enc(domain)}`),
  flushCache: (name: string) => request<Deployment>('POST', `/api/v1/apps/${enc(name)}/cache/flush`),

  dbTables: (name: string) => request<DbTable[]>('GET', `/api/v1/apps/${enc(name)}/db/tables`),
  dbRows: (name: string, table: string, opts: { limit?: number; offset?: number; sort?: string; dir?: 'asc' | 'desc' } = {}) =>
    request<DbRowsPage>('GET', `/api/v1/apps/${enc(name)}/db/tables/${enc(table)}/rows${q(opts)}`),
  dbQuery: (name: string, sql: string, write: boolean) => request<DbResult>('POST', `/api/v1/apps/${enc(name)}/db/query`, { sql, write }),

  storageList: (name: string, prefix: string, token?: string) =>
    request<StorageListing>('GET', `/api/v1/apps/${enc(name)}/storage/objects${q({ prefix, token })}`),
  storageHead: (name: string, key: string) => request<StorageObject>('GET', `/api/v1/apps/${enc(name)}/storage/object${q({ key })}`),
  storagePresign: (name: string, body: { key: string; method: 'GET' | 'PUT'; contentType?: string; size?: number }) =>
    request<Presigned>('POST', `/api/v1/apps/${enc(name)}/storage/presign`, body),
  storageFolder: (name: string, prefix: string) => request<{ prefix: string }>('POST', `/api/v1/apps/${enc(name)}/storage/folders`, { prefix }),
  storageDelete: (name: string, keys: string[]) => request<{ deleted: number }>('POST', `/api/v1/apps/${enc(name)}/storage/delete`, { keys }),

  // ---- workspace admin: what happened here
  workspaceAudit: (limit = 200) => request<AuditEvent[]>('GET', `/api/v1/workspace/audit${q({ limit })}`),

  // ---- operator (the platform team): platform-wide, across every workspace
  operatorUsers: () => request<OperatorUser[]>('GET', '/api/v1/operator/users'),
  setOperator: (id: string, operator: boolean) => request<OperatorUser>('PATCH', `/api/v1/operator/users/${enc(id)}`, { operator }),
  operatorWorkspaces: () => request<OperatorWorkspace[]>('GET', '/api/v1/operator/workspaces'),
  setWorkspaceBillingExempt: (id: string, exempt: boolean) => request<OperatorWorkspace>('PUT', `/api/v1/operator/workspaces/${enc(id)}/billing`, { exempt }),
  operatorAudit: (limit = 200) => request<AuditEvent[]>('GET', `/api/v1/operator/audit${q({ limit })}`),
  operatorDatabase: () => request<OperatorDatabase>('GET', '/api/v1/operator/database'),
  operatorDatabaseAction: (slug: string, action: OperatorDatabaseAction) =>
    request<void>('POST', `/api/v1/operator/database/${enc(slug)}/${action}`),
}
