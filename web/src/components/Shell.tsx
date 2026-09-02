import { Link, NavLink, Outlet } from 'react-router-dom'
import { useSession } from './Session'

export function Shell() {
  const { me, meta, signOut } = useSession()
  const initial = (me.name || me.email).trim().charAt(0).toUpperCase()

  return (
    <>
      <header className="topbar">
        <div className="topbar__inner">
          <Link to="/" className="wordmark" aria-label="Runway home">
            <span className="wordmark__mark" aria-hidden="true" />
            Runway
          </Link>
          <span className="pill">{meta.stage}</span>
          <nav className="topnav" aria-label="Primary">
            <NavLink to="/" end>
              Apps
            </NavLink>
            {me.role === 'admin' && <NavLink to="/admin">Admin</NavLink>}
          </nav>
          <div className="topbar__user">
            <span className="small muted truncate" title={me.email}>
              {me.email}
            </span>
            <span className="avatar" aria-hidden="true">
              {initial}
            </span>
            <button className="btn btn--ghost btn--sm" onClick={() => void signOut()}>
              Sign out
            </button>
          </div>
        </div>
      </header>
      <div className="sandbox-banner">
        <b>Sandbox environment</b> — not for production data.
      </div>
      <main className="grow">
        <Outlet />
      </main>
    </>
  )
}
