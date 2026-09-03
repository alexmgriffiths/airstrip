import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api, ApiError } from '../api/client'
import type { Meta, User } from '../api/types'
import { SignIn } from '../pages/SignIn'
import { Button } from '../ui/Button/Button'
import { Card, CardBody } from '../ui/Card/Card'
import { Loading } from '../ui/Feedback/Feedback'

export type Session = {
  me: User
  meta: Meta
  signOut: () => Promise<void>
}

export const SessionContext = createContext<Session | null>(null)

export const fallbackMeta: Meta = {
  platform: 'runway',
  stage: 'sandbox',
  baseDomain: '',
  githubOrg: '',
  githubAppConfigured: false,
  githubInstallUrl: '',
  authGating: false,
  authRedirectUri: '',
}

/**
 * Loads platform meta and the current user. Renders the sign-in page when the
 * API says 401, the children otherwise. Everything under it can rely on a
 * signed-in user via useSession().
 */
export function SessionProvider({ children }: { children: ReactNode }) {
  const [meta, setMeta] = useState<Meta | null>(null)
  const [me, setMe] = useState<User | null>(null)
  const [status, setStatus] = useState<'loading' | 'anonymous' | 'ready' | 'error'>('loading')
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    setStatus('loading')
    try {
      const [m, u] = await Promise.all([
        api.meta().catch(() => fallbackMeta),
        api.me().catch((e: unknown) => {
          if (e instanceof ApiError && e.status === 401) return null
          throw e
        }),
      ])
      setMeta(m)
      setMe(u)
      setStatus(u ? 'ready' : 'anonymous')
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Runway is not reachable right now.')
      setStatus('error')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const signOut = useCallback(async () => {
    await api.logout()
    setMe(null)
    setStatus('anonymous')
  }, [])

  if (status === 'loading') {
    return (
      <div className="signin">
        <Loading>Checking your session</Loading>
      </div>
    )
  }
  if (status === 'error') {
    return (
      <div className="signin">
        <Card className="signin__card">
          <CardBody className="stack">
            <h2>Runway is not reachable</h2>
            <p className="muted">{error}</p>
            <div>
              <Button onClick={() => void load()}>Try again</Button>
            </div>
          </CardBody>
        </Card>
      </div>
    )
  }
  if (status === 'anonymous' || !me || !meta) {
    return <SignIn meta={meta ?? fallbackMeta} />
  }
  return <SessionContext.Provider value={{ me, meta, signOut }}>{children}</SessionContext.Provider>
}

export function useSession(): Session {
  const s = useContext(SessionContext)
  if (!s) throw new Error('useSession must be used inside SessionProvider')
  return s
}
