import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import type { Workspace } from '../../api/types'
import { Button } from '../Button/Button'
import { Input } from '../Form/Input'
import { Popover } from '../Popover/Popover'
import './WorkspaceMenu.css'

/**
 * The workspace you are in, as a button in the top bar. Opens a menu with
 * every workspace you belong to (the current one marked), a "New workspace"
 * row that turns into a name field, and a link to the workspace's settings.
 */
export function WorkspaceMenu({
  current,
  workspaces,
  onSwitch,
  onCreate,
  settingsTo = '/workspace',
}: {
  current: Workspace
  workspaces: Workspace[]
  onSwitch: (id: string) => void | Promise<void>
  onCreate: (name: string) => Promise<void>
  settingsTo?: string
}) {
  const [open, setOpen] = useState(false)
  const [naming, setNaming] = useState(false)
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const close = () => {
    setOpen(false)
    setNaming(false)
    setName('')
    setError(null)
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    const n = name.trim()
    if (!n) return
    setBusy(true)
    setError(null)
    try {
      await onCreate(n)
      close()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create the workspace.')
    } finally {
      setBusy(false)
    }
  }

  const list = workspaces.some((w) => w.id === current.id) ? workspaces : [current, ...workspaces]
  return (
    <Popover
      open={open}
      onClose={close}
      trigger={
        <button type="button" className="wsmenu__trigger" aria-haspopup="dialog" aria-expanded={open} onClick={() => (open ? close() : setOpen(true))} title="Switch workspace">
          <span className="wsmenu__name">{current.name}</span>
          <span className="wsmenu__chev" aria-hidden="true">
            ⌄
          </span>
        </button>
      }
    >
      <div className="wsmenu">
        <div className="eyebrow">Workspaces</div>
        <ul className="wsmenu__list" role="list">
          {list.map((w) => {
            const on = w.id === current.id
            return (
              <li key={w.id}>
                <button
                  type="button"
                  className={`wsmenu__item${on ? ' is-current' : ''}`}
                  aria-current={on ? 'true' : undefined}
                  onClick={() => {
                    if (!on) void onSwitch(w.id)
                    close()
                  }}
                >
                  <span className="wsmenu__check" aria-hidden="true">
                    {on ? '✓' : ''}
                  </span>
                  <span className="wsmenu__label">
                    <span className="truncate">{w.name}</span>
                    <span className="wsmenu__role">{w.role}</span>
                  </span>
                </button>
              </li>
            )
          })}
        </ul>
        <div className="wsmenu__foot">
          {naming ? (
            <form className="wsmenu__new" onSubmit={submit}>
              <Input
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Workspace name"
                aria-label="New workspace name"
                maxLength={60}
                disabled={busy}
              />
              <Button type="submit" size="sm" variant="primary" loading={busy} disabled={!name.trim()}>
                Create
              </Button>
              {error && (
                <span className="field__error" role="alert">
                  {error}
                </span>
              )}
            </form>
          ) : (
            <button type="button" className="wsmenu__item" onClick={() => setNaming(true)}>
              <span className="wsmenu__check" aria-hidden="true">
                +
              </span>
              <span className="wsmenu__label">New workspace</span>
            </button>
          )}
          <Link to={settingsTo} className="wsmenu__item" onClick={close}>
            <span className="wsmenu__check" aria-hidden="true" />
            <span className="wsmenu__label">Workspace settings</span>
          </Link>
        </div>
      </div>
    </Popover>
  )
}
