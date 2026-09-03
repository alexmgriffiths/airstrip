import { Outlet, useLocation } from 'react-router-dom'
import { SandboxBanner, TopBar, type Crumb } from '../ui/TopBar/TopBar'
import { useSession } from './Session'

/** Breadcrumbs are derived from the URL, so every route gets them for free. */
export function crumbsFor(pathname: string): Crumb[] {
  const parts = pathname.split('/').filter(Boolean)
  if (parts.length === 0) return []
  if (parts[0] === 'new') return [{ label: 'New app' }]
  if (parts[0] === 'admin') return [{ label: 'Admin' }]
  if (parts[0] === 'apps' && parts[1]) return [{ label: decodeURIComponent(parts[1]) }]
  return []
}

export function Shell() {
  const { me, meta, signOut } = useSession()
  const { pathname } = useLocation()
  return (
    <>
      <TopBar crumbs={crumbsFor(pathname)} stage={meta.stage} user={me} onSignOut={() => void signOut()} />
      <SandboxBanner />
      <main className="grow" style={{ display: 'flex', flexDirection: 'column' }}>
        <Outlet />
      </main>
    </>
  )
}
