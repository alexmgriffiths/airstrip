import { Fragment } from 'react'
import { Link, NavLink } from 'react-router-dom'
import type { User } from '../../api/types'
import { Button } from '../Button/Button'
import { Chip } from '../Chip/Chip'
import { Avatar, Wordmark } from '../Identity/Identity'
import './TopBar.css'

export type Crumb = { label: string; to?: string }

/**
 * The breadcrumb top bar: wordmark, stage, "/ echo"-style crumbs on the
 * left; Admin (for admins), the signed-in person and Sign out on the right.
 */
export function TopBar({
  crumbs,
  stage,
  user,
  onSignOut,
}: {
  crumbs: Crumb[]
  stage: string
  user: User
  onSignOut: () => void
}) {
  return (
    <header className="topbar">
      <div className="topbar__inner">
        <nav className="topbar__crumbs" aria-label="Breadcrumb">
          <Link to="/" className="topbar__home" aria-label="Runway home">
            <Wordmark />
          </Link>
          {stage && (
            <Chip mono title="Every app here runs in the sandbox account">
              {stage}
            </Chip>
          )}
          {crumbs.map((c, i) => (
            <Fragment key={`${c.label}-${i}`}>
              <span className="topbar__sep" aria-hidden="true">
                /
              </span>
              {c.to ? (
                <Link to={c.to} className="topbar__crumb">
                  {c.label}
                </Link>
              ) : (
                <span className="topbar__crumb is-current" aria-current="page">
                  {c.label}
                </span>
              )}
            </Fragment>
          ))}
        </nav>
        <div className="topbar__right">
          {user.role === 'admin' && (
            <NavLink to="/admin" className={({ isActive }) => `topbar__link${isActive ? ' is-active' : ''}`}>
              Admin
            </NavLink>
          )}
          <span className="topbar__user" title={user.email}>
            <Avatar name={user.name || user.email} />
            <span className="topbar__email">{user.email}</span>
          </span>
          <Button variant="ghost" size="sm" onClick={onSignOut}>
            Sign out
          </Button>
        </div>
      </div>
    </header>
  )
}

/** The persistent guardrail. Always rendered under the top bar. */
export function SandboxBanner() {
  return (
    <div className="sandbox-banner" role="note">
      <strong>Sandbox</strong>
      <span aria-hidden="true">·</span>
      <span>not for production data</span>
    </div>
  )
}
