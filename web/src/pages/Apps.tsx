import { useState } from 'react'
import { api } from '../api/client'
import type { App } from '../api/types'
import { useSession } from '../components/Session'
import { usePoll } from '../lib/usePoll'
import { AppCard } from '../ui/AppCard/AppCard'
import { Button } from '../ui/Button/Button'
import { EmptyState, ErrorNote } from '../ui/Feedback/Feedback'
import { SkeletonCards } from '../ui/Skeleton/Skeleton'
import { isInProgress } from '../ui/Status/Status'
import './Apps.css'

export function Apps() {
  const { me } = useSession()
  // Poll only while a deployment is in flight; otherwise one fetch is enough.
  const [apps, setApps] = useState<App[] | null>(null)
  const busy = !!apps?.some((a) => isInProgress(a.latestDeployment))
  const { data, error, loading } = usePoll(api.apps, { intervalMs: 10_000, active: busy })
  if (data !== apps) setApps(data)

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>Apps</h1>
          <p className="small">
            {apps ? `${apps.length} ${apps.length === 1 ? 'app' : 'apps'}` : ''}
            {apps && me.role === 'admin' ? ' across the sandbox' : ''}
          </p>
        </div>
        <Button to="/new" variant="primary">
          New app
        </Button>
      </div>

      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !apps && <SkeletonCards />}

      {apps && apps.length === 0 && (
        <div className="stack stack--lg">
          <EmptyState
            title="No apps yet"
            body="Connect a GitHub repository and Runway builds it, hosts it, and gives it an address. No AWS, no tickets."
            action={{ to: '/new', label: 'Create your first app' }}
          />
          <div className="board board--preview" aria-hidden="true">
            <AppCard app={previewApp(me.email)} />
          </div>
        </div>
      )}

      {apps && apps.length > 0 && <AppsBoard apps={apps} showOwner={me.role === 'admin'} />}
    </div>
  )
}

/** A ghost card for the empty board, so the first thing people see is what they will get. */
function previewApp(owner: string): App {
  const now = new Date().toISOString()
  return {
    id: 'preview', name: 'your-app', url: 'https://your-app.sandbox.fufild.com', ownerId: '', ownerEmail: owner, repoId: 0, repoFullName: 'fufild/your-app',
    defaultBranch: 'main', rootDir: '', framework: 'next', builder: 'buildpacks', buildCommand: 'npm run build', startCommand: 'npm start', outputDir: '', port: 8080,
    healthPath: '/', cpu: 256, memoryMb: 512, replicas: 1, hasDatabase: false, hasCache: false, requireAuth: false, hasStorage: false, storageRetentionDays: 0, notify: true, kind: 'web', managedByConfig: [], hasIcon: false,
    status: 'active', createdAt: now, updatedAt: now,
    latestDeployment: { id: 'p', appId: 'preview', number: 1, commitSha: '0000000', commitMessage: 'Your first commit', trigger: 'push', triggeredBy: 'github', status: 'live', buildStatus: 'succeeded', rolloutStatus: 'succeeded', imageUri: 'x', scanPassed: true, scanFindings: [], scanSummary: '', stackEvent: '', startedAt: now, finishedAt: now },
  }
}

/** The card grid. Owner shown for admins, who see everyone's apps. */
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
