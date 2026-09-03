import { useState } from 'react'
import { api } from '../api/client'
import type { App } from '../api/types'
import { useSession } from '../components/Session'
import { usePoll } from '../lib/usePoll'
import { AppCard } from '../ui/AppCard/AppCard'
import { Button } from '../ui/Button/Button'
import { EmptyState, ErrorNote, Loading } from '../ui/Feedback/Feedback'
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
      {loading && !apps && <Loading>Loading apps</Loading>}

      {apps && apps.length === 0 && (
        <EmptyState
          title="No apps yet"
          body="Connect a GitHub repository and Runway builds it, hosts it, and gives it an address. No AWS, no tickets."
          action={{ to: '/new', label: 'Create your first app' }}
        />
      )}

      {apps && apps.length > 0 && <AppsBoard apps={apps} showOwner={me.role === 'admin'} />}
    </div>
  )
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
