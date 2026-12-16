import { useState } from 'react'
import { Navigate } from 'react-router-dom'
import { api } from '../api/client'
import type { App } from '../api/types'
import { CappedNotice } from '../components/billing/BillingNotice'
import { useSession } from '../components/Session'
import { fallbackTierLimits } from '../lib/limits'
import { useOnboarding } from '../lib/onboarding'
import { useProduct } from '../lib/product'
import { usePoll } from '../lib/usePoll'
import { AppCard } from '../ui/AppCard/AppCard'
import { Button } from '../ui/Button/Button'
import { EmptyState, ErrorNote } from '../ui/Feedback/Feedback'
import { SkeletonCards } from '../ui/Skeleton/Skeleton'
import { isInProgress } from '../ui/Status/Status'
import './Apps.css'

export function Apps() {
  const { me, meta } = useSession()
  const product = useProduct()
  // Poll only while a deployment is in flight; otherwise one fetch is enough.
  const [apps, setApps] = useState<App[] | null>(null)
  const busy = !!apps?.some((a) => isInProgress(a.latestDeployment))
  const { data, error, loading } = usePoll(api.apps, { intervalMs: 10_000, active: busy, deps: [me.workspace.id] })
  if (data !== apps) setApps(data)
  const ob = useOnboarding(me.workspace.id)

  // First run: nothing installed or no card yet sends you to the welcome flow;
  // an empty board with everything met shows it once, until dismissed.
  if (!ob.loading && !ob.error && (ob.unmet || (apps && apps.length === 0 && !ob.dismissed))) return <Navigate to="/welcome" replace />

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>Apps</h1>
          <p className="small">{apps ? `${apps.length} ${apps.length === 1 ? 'app' : 'apps'} in ${me.workspace.name}` : ''}</p>
        </div>
        <Button to="/new" variant="primary">
          New app
        </Button>
      </div>

      {ob.billing && <CappedNotice billing={ob.billing} />}
      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !apps && <SkeletonCards />}

      {apps && apps.length === 0 && (
        <div className="stack stack--lg">
          <EmptyState
            title="No apps yet"
            body={`Connect a GitHub repository and ${product.name} builds it, hosts it, and gives it an address. No AWS, no tickets.`}
            action={{ to: '/new', label: 'Create your first app' }}
          />
          <div className="board board--preview" aria-hidden="true">
            <AppCard app={previewApp(me.email || me.login, meta.baseDomain)} />
          </div>
        </div>
      )}

      {apps && apps.length > 0 && <AppsBoard apps={apps} showOwner={me.workspace.role !== 'member'} />}
    </div>
  )
}

/** A ghost card for the empty board, so the first thing people see is what they will get. */
function previewApp(owner: string, baseDomain: string): App {
  const now = new Date().toISOString()
  return {
    id: 'preview', name: 'your-app', slug: 'your-app-7f3k', workspaceId: '', url: `https://your-app-7f3k.${baseDomain || 'example.com'}`, ownerId: '', ownerEmail: owner, repoId: 0, repoFullName: 'your-org/your-app',
    defaultBranch: 'main', rootDir: '', framework: 'next', builder: 'buildpacks', buildCommand: 'npm run build', startCommand: 'npm start', outputDir: '', port: 8080,
    healthPath: '/', cpu: 256, memoryMb: 512, replicas: 1, hasDatabase: false, hasCache: false, requireAuth: false, hasStorage: false, storageRetentionDays: 0, notify: true, tier: 'standard', limits: fallbackTierLimits.standard, kind: 'web', managedByConfig: [], hasIcon: false,
    runtime: 'serverless', runtimeLabel: 'Serverless', detectedRuntime: 'serverless', runtimeReason: 'Next.js deploys serverless through its adapter.', runtimeNotice: '', runtimeNoticeAt: null, staticMode: '', runtimes: [],
    status: 'active', createdAt: now, updatedAt: now,
    latestDeployment: { id: 'p', appId: 'preview', number: 1, commitSha: '0000000', commitMessage: 'Your first commit', trigger: 'push', triggeredBy: 'github', status: 'live', buildStatus: 'succeeded', rolloutStatus: 'succeeded', imageUri: 'x', scanPassed: true, scanFindings: [], scanSummary: '', scanBlocked: '', stackEvent: '', startedAt: now, finishedAt: now, artifact: 'your-app-7f3k/0000000', note: '' },
  }
}

/** The card grid: every app in the workspace. Owner shown for workspace owners and admins. */
export function AppsBoard({ apps, showOwner }: { apps: App[]; showOwner?: boolean }) {
  return (
    <div className="board" role="list" aria-label="Apps">
      {apps.map((a) => (
        <div role="listitem" key={a.id}>
          <AppCard app={a} showOwner={showOwner} />
        </div>
      ))}
    </div>
  )
}
