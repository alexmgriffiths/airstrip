import type {
  AllowRequest,
  AllowRule,
  App,
  AuditEvent,
  CreateApp,
  CronJob,
  CronJobInput,
  CronRun,
  DbResult,
  DbRowsPage,
  DbTable,
  Deployment,
  EnvVar,
  LogLines,
  Meta,
  MetricRangeName,
  EgressResult,
  MetricsResult,
  NotificationsStatus,
  Plan,
  Presigned,
  Repo,
  Role,
  ScanAllow,
  StorageListing,
  StorageObject,
  UpdateApp,
  User,
} from './types'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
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
    throw new ApiError(res.status, msg)
  }
  return data as T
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
  logout: () => request<void>('POST', '/auth/logout'),

  repos: () => request<Repo[]>('GET', '/api/v1/repos'),
  plan: (repoId: number, rootDir?: string) => request<Plan>('GET', `/api/v1/repos/${repoId}/plan${q({ rootDir })}`),
  requestRepo: (repoId: number, note: string) => request<void>('POST', `/api/v1/repos/${repoId}/request`, { note }),

  apps: () => request<App[]>('GET', '/api/v1/apps'),
  createApp: (body: CreateApp) => request<App>('POST', '/api/v1/apps', body),
  app: (name: string) => request<App>('GET', `/api/v1/apps/${enc(name)}`),
  updateApp: (name: string, body: UpdateApp) => request<App>('PATCH', `/api/v1/apps/${enc(name)}`, body),
  deleteApp: (name: string) => request<void>('DELETE', `/api/v1/apps/${enc(name)}`),

  deploy: (name: string) => request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deploy`),
  deployments: (name: string) => request<Deployment[]>('GET', `/api/v1/apps/${enc(name)}/deployments`),
  deployment: (name: string, n: number) => request<Deployment>('GET', `/api/v1/apps/${enc(name)}/deployments/${n}`),
  rollback: (name: string, n: number) =>
    request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deployments/${n}/rollback`),
  cancelDeployment: (name: string, n: number) =>
    request<Deployment>('POST', `/api/v1/apps/${enc(name)}/deployments/${n}/cancel`),
  buildLogs: (name: string, n: number) => request<LogLines>('GET', `/api/v1/apps/${enc(name)}/deployments/${n}/logs`),
  logs: (name: string, since?: string | null, limit = 200, task?: string | null) =>
    request<LogLines>('GET', `/api/v1/apps/${enc(name)}/logs${q({ limit, since, task })}`),

  env: (name: string) => request<EnvVar[]>('GET', `/api/v1/apps/${enc(name)}/env`),
  setEnv: (name: string, vars: Record<string, string>) =>
    request<EnvVar[]>('PUT', `/api/v1/apps/${enc(name)}/env`, { vars }),
  deleteEnv: (name: string, key: string) => request<void>('DELETE', `/api/v1/apps/${enc(name)}/env/${enc(key)}`),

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
  adminNotifications: () => request<NotificationsStatus>('GET', '/api/v1/admin/notifications'),
  adminSetSlack: (webhookUrl: string) => request<NotificationsStatus>('PUT', '/api/v1/admin/notifications/slack', { webhookUrl }),
  adminTestSlack: () => request<void>('POST', '/api/v1/admin/notifications/slack/test'),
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

  adminUsers: () => request<User[]>('GET', '/api/v1/admin/users'),
  setRole: (id: string, role: Role) => request<User>('PATCH', `/api/v1/admin/users/${enc(id)}`, { role }),
  adminAudit: (limit = 200) => request<AuditEvent[]>('GET', `/api/v1/admin/audit${q({ limit })}`),
  allowlist: () => request<AllowRule[]>('GET', '/api/v1/admin/allowlist'),
  addAllow: (pattern: string, note: string) => request<AllowRule[]>('POST', '/api/v1/admin/allowlist', { pattern, note }),
  removeAllow: (pattern: string) => request<void>('DELETE', `/api/v1/admin/allowlist/${enc(pattern)}`),
  allowRequests: () => request<AllowRequest[]>('GET', '/api/v1/admin/allowlist/requests'),
  dismissRequest: (repo: string) => request<void>('POST', '/api/v1/admin/allowlist/requests/dismiss', { repo }),
  scanAllowlist: () => request<ScanAllow[]>('GET', '/api/v1/admin/scan-allowlist'),
  addScanAllow: (id: string, note: string, where?: { appName: string; deployment: number }) =>
    request<ScanAllow[]>('POST', '/api/v1/admin/scan-allowlist', { id, note, ...(where ?? {}) }),
  removeScanAllow: (id: string) => request<void>('DELETE', `/api/v1/admin/scan-allowlist/${enc(id)}`),
}
