import { Fragment, useState } from 'react'
import { Link } from 'react-router-dom'
import type { User, Workspace } from '../../api/types'
import { useProduct } from '../../lib/product'
import { Button } from '../Button/Button'
import { Chip } from '../Chip/Chip'
import { Avatar, Wordmark } from '../Identity/Identity'
import { Popover } from '../Popover/Popover'
import { ThemeToggle } from '../ThemeToggle/ThemeToggle'
import { WorkspaceMenu } from '../WorkspaceMenu/WorkspaceMenu'
import './TopBar.css'

export type Crumb = { label: string; to?: string }

/**
 * The top bar: wordmark, the workspace switcher, stage, "/ echo"-style
 * crumbs on the left; the theme toggle and the account menu (Account,
 * Operator console for operators, Sign out) on the right. An amber "Operator" chip
 * marks the operator console.
 */
export function TopBar({
  crumbs,
  stage,
  user,
  workspaces,
  onSwitchWorkspace,
  onCreateWorkspace,
  onSignOut,
  operatorMode,
}: {
  crumbs: Crumb[]
  stage: string
  user: User
  /** Every workspace the person belongs to; the current one comes from `user.workspace`. */
  workspaces?: Workspace[]
  onSwitchWorkspace?: (id: string) => void | Promise<void>
  onCreateWorkspace?: (name: string) => Promise<void>
  onSignOut: () => void
  /** On the operator console: shows the chip. */
  operatorMode?: boolean
}) {
  const product = useProduct()
  const [account, setAccount] = useState(false)
  return (
    <header className="topbar">
      <div className="topbar__inner">
        <nav className="topbar__crumbs" aria-label="Breadcrumb">
          <Link to="/" className="topbar__home" aria-label={`${product.name} home`}>
            <Wordmark />
          </Link>
          <span className="topbar__workspace">
            <WorkspaceMenu
              current={user.workspace}
              workspaces={workspaces ?? [user.workspace]}
              onSwitch={(id) => onSwitchWorkspace?.(id)}
              onCreate={(name) => (onCreateWorkspace ? onCreateWorkspace(name) : Promise.resolve())}
            />
          </span>
          {stage && (
            <Chip mono title={`Stage: ${stage}`}>
              {stage}
            </Chip>
          )}
          {operatorMode && (
            <Chip tone="warn" title="You are on the operator console: everything here applies across every workspace.">
              Operator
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
          <ThemeToggle />
          <Popover
            open={account}
            onClose={() => setAccount(false)}
            align="end"
            trigger={
              <button type="button" className="topbar__user" title={user.email || user.login} aria-haspopup="dialog" aria-expanded={account} onClick={() => setAccount((v) => !v)}>
                <Avatar name={user.name || user.login} />
                <span className="topbar__email">{user.login}</span>
                <span className="topbar__chev" aria-hidden="true">
                  ⌄
                </span>
              </button>
            }
          >
            <div className="topbar__menu">
              <div className="topbar__menu-who">
                <span className="strong truncate">{user.name || user.login}</span>
                <span className="small muted truncate">{user.email}</span>
              </div>
              <Link to="/account" className="topbar__menu-item" onClick={() => setAccount(false)}>
                Account
              </Link>
              {user.operator && (
                <Link to="/operator" className="topbar__menu-item" onClick={() => setAccount(false)}>
                  Operator console
                </Link>
              )}
              <Button
                variant="ghost"
                size="sm"
                className="topbar__menu-item"
                onClick={() => {
                  setAccount(false)
                  onSignOut()
                }}
              >
                Sign out
              </Button>
            </div>
          </Popover>
        </div>
      </div>
    </header>
  )
}
