import { OpenFeatureProvider } from '@openfeature/react-sdk'
import { useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { api, ApiError } from '../api/client'
import type { Meta, User } from '../api/types'
import { applyFeatures, sessionFeatures } from '../lib/features'
import { fallbackMeta } from '../lib/meta'
import { ProductContext, productOf } from '../lib/product'
import { MetaContext, SessionContext, type Session } from '../lib/session'
import { initTelemetry } from '../lib/telemetry'
import { SignIn } from '../pages/SignIn'
import { Button } from '../ui/Button/Button'
import { Card, CardBody } from '../ui/Card/Card'
import { Loading } from '../ui/Feedback/Feedback'

export { fallbackMeta }

/**
 * Loads platform meta and the current user. Renders the sign-in page when the
 * API says 401, the children otherwise. Everything under it can rely on a
 * signed-in user via useSession(). The product name and slug from meta are
 * provided to every state, sign-in included, through useProduct().
 */
export function SessionProvider({ children, anonymousOk }: { children: ReactNode; anonymousOk?: boolean }) {
  const [meta, setMeta] = useState<Meta | null>(null)
  const [me, setMe] = useState<User | null>(null)
  const [status, setStatus] = useState<'loading' | 'anonymous' | 'ready' | 'error'>('loading')
  const [error, setError] = useState<{ text: string | null; reference?: string } | null>(null)
  const product = useMemo(() => productOf(meta ?? fallbackMeta), [meta])

  // The tab title while there is no page yet; Shell and SignIn own it after that.
  useEffect(() => {
    if (status === 'loading' || status === 'error') document.title = product.name
  }, [status, product.name])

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
      // A null message means "nothing answered"; the render below names the product.
      setError(e instanceof ApiError ? { text: e.message, reference: e.traceId ?? undefined } : { text: null })
      setStatus('error')
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  // Feature flags follow meta and /me: whichever answered last decides what the UI shows.
  useEffect(() => {
    if (status === 'loading') return
    const m = meta ?? fallbackMeta
    void applyFeatures(sessionFeatures(m, me), { userId: me?.id, workspaceId: me?.workspace.id })
  }, [status, meta, me])

  // Tracing follows the same two answers: on when meta says so (the SDK loads
  // only then), and every span names the person and workspace /me reports.
  useEffect(() => {
    if (status === 'loading') return
    const m = meta ?? fallbackMeta
    void initTelemetry({ enabled: !!m.telemetry, product: productOf(m), userId: me?.id, workspaceId: me?.workspace.id })
  }, [status, meta, me])

  const signOut = useCallback(async () => {
    await api.logout()
    setMe(null)
    setStatus('anonymous')
  }, [])

  const refresh = useCallback(async () => {
    try {
      const u = await api.me()
      setMe(u)
      setStatus('ready')
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) {
        setMe(null)
        setStatus('anonymous')
      }
    }
  }, [])

  let body: ReactNode
  if (status === 'loading') {
    body = (
      <div className="signin">
        <Loading>Checking your session</Loading>
      </div>
    )
  } else if (status === 'error') {
    body = (
      <div className="signin">
        <Card className="signin__card">
          <CardBody className="stack">
            <h2>{product.name} is not reachable</h2>
            <p className="muted">{error?.text ?? `${product.name} is not reachable right now.`}</p>
            {error?.reference && (
              <p className="muted" style={{ fontSize: 'var(--fs-xs)' }}>
                Reference: <code>{error.reference}</code>
              </p>
            )}
            <div>
              <Button onClick={() => void load()}>Try again</Button>
            </div>
          </CardBody>
        </Card>
      </div>
    )
  } else if (status === 'anonymous' || !me || !meta) {
    // Pages that work signed out (the invite page) get meta and no session.
    body = anonymousOk ? children : <SignIn meta={meta ?? fallbackMeta} />
  } else {
    body = <SessionContext.Provider value={{ me, meta, signOut, setMe, refresh }}>{children}</SessionContext.Provider>
  }
  return (
    <OpenFeatureProvider suspendUntilReady={false} suspendWhileReconciling={false}>
      <ProductContext.Provider value={product}>
        <MetaContext.Provider value={meta ?? fallbackMeta}>{body}</MetaContext.Provider>
      </ProductContext.Provider>
    </OpenFeatureProvider>
  )
}

export function useSession(): Session {
  const s = useContext(SessionContext)
  if (!s) throw new Error('useSession must be used inside SessionProvider')
  return s
}

