import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { api } from '../api/client'
import { usePageTitle } from '../lib/product'
import { usePoll } from '../lib/usePoll'
import { TopBar, type Crumb } from '../ui/TopBar/TopBar'
import { useSession } from './Session'

/** Breadcrumbs are derived from the URL, so every route gets them for free. */
export function crumbsFor(pathname: string): Crumb[] {
  const parts = pathname.split('/').filter(Boolean)
  if (parts.length === 0) return []
  if (parts[0] === 'new') return [{ label: 'New app' }]
  if (parts[0] === 'welcome') return [{ label: 'Welcome' }]
  if (parts[0] === 'account') return [{ label: 'Account' }]
  if (parts[0] === 'workspace' || parts[0] === 'admin') return [{ label: 'Workspace settings' }]
  if (parts[0] === 'operator') return [{ label: 'Operator console' }]
  if (parts[0] === 'apps' && parts[1]) return [{ label: decodeURIComponent(parts[1]) }]
  return []
}

export function Shell() {
  const { me, meta, signOut, refresh } = useSession()
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const crumbs = crumbsFor(pathname)
  usePageTitle(crumbs.map((c) => c.label).join(' · ') || undefined)
  const workspaces = usePoll(api.workspaces, { deps: [me.workspace.id] })

  async function switchTo(id: string) {
    await api.switchWorkspace(id)
    await refresh()
    navigate('/')
  }
  async function create(name: string) {
    await api.createWorkspace(name)
    await refresh()
    await workspaces.reload()
    navigate('/')
  }

  return (
    <>
      <TopBar
        crumbs={crumbs}
        stage={meta.stage}
        user={me}
        workspaces={workspaces.data ?? undefined}
        onSwitchWorkspace={switchTo}
        onCreateWorkspace={create}
        onSignOut={() => void signOut()}
        operatorMode={pathname.startsWith('/operator')}
      />
      <main className="grow" style={{ display: 'flex', flexDirection: 'column' }}>
        <Outlet />
      </main>
    </>
  )
}
