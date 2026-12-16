import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, ApiError, failure } from '../api/client'
import { CloseAccountCard, IdentityCard, type BlockingWorkspace } from '../components/account/AccountCards'
import { useSession } from '../components/Session'
import { usePoll } from '../lib/usePoll'
import { SideIndex } from '../ui/SideIndex/SideIndex'
import { useToast } from '../ui/Toast/Toast'
import '../components/settings/Settings.css'

const index = [
  { id: 'identity', label: 'Your account' },
  { id: 'close', label: 'Close account', tone: 'danger' as const },
]

/**
 * Everything about the person rather than a workspace: the identity GitHub
 * gave us, and the one irreversible thing they can do to it. Reached from the
 * account menu in the top bar.
 */
export function Account() {
  const { me, refresh } = useSession()
  const toast = useToast()
  const navigate = useNavigate()
  const workspaces = usePoll(api.workspaces, { deps: [me.id] })
  const [error, setError] = useState<string | null>(null)
  const [blocking, setBlocking] = useState<BlockingWorkspace[]>([])

  /** A workspace a 409 named, with a way to open it if the person is still in it. */
  function blockedBy(names: string[]): BlockingWorkspace[] {
    return names.map((name) => {
      const ws = (workspaces.data ?? []).find((w) => w.name === name || w.slug === name)
      if (!ws) return { name }
      return {
        name: ws.name,
        onOpen: async () => {
          if (ws.id !== me.workspace.id) {
            await api.switchWorkspace(ws.id)
            await refresh()
          }
          navigate('/workspace#members')
        },
      }
    })
  }

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>Account</h1>
          <p className="small">Who you are signed in as, and how to close the account.</p>
        </div>
      </div>
      <div className="settings">
        <SideIndex items={index} />
        <div className="settings__sections">
          <IdentityCard me={me} />
          <CloseAccountCard
            me={me}
            error={error}
            blocking={blocking}
            onClose={async () => {
              setError(null)
              setBlocking([])
              try {
                await api.closeAccount()
                toast.notify('Your account is closed.')
                await refresh()
                navigate('/')
              } catch (e) {
                if (e instanceof ApiError && e.status === 409) {
                  setError(e.message)
                  setBlocking(blockedBy(Array.isArray(e.data.workspaces) ? (e.data.workspaces as string[]) : []))
                } else {
                  const f = failure(e, 'Could not close the account.')
                  setError(f.text)
                  toast.fail(f)
                }
              }
            }}
          />
        </div>
      </div>
    </div>
  )
}
