import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { api, ApiError } from '../api/client'
import type { InviteInfo } from '../api/types'
import { useSessionMaybe } from '../lib/session'
import { usePageTitle, useProduct } from '../lib/product'
import { Button } from '../ui/Button/Button'
import { Card, CardBody } from '../ui/Card/Card'
import { ErrorNote, Loading, Notice } from '../ui/Feedback/Feedback'
import { Wordmark } from '../ui/Identity/Identity'
import './SignIn.css'

/**
 * What an invite link opens, signed in or not. Says who invited whom into
 * which workspace, then either sends the person to GitHub to sign in (and
 * back here) or joins them and switches into the workspace.
 */
export function InvitePage() {
  const { token = '' } = useParams()
  const session = useSessionMaybe()
  const product = useProduct()
  const navigate = useNavigate()
  usePageTitle('Invitation')
  const [info, setInfo] = useState<InviteInfo | null>(null)
  const [state, setState] = useState<'loading' | 'ok' | 'expired' | 'missing' | 'error'>('loading')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let cancelled = false
    api
      .inviteInfo(token)
      .then((i) => {
        if (cancelled) return
        setInfo(i)
        setState('ok')
      })
      .catch((e: unknown) => {
        if (cancelled) return
        if (e instanceof ApiError && e.status === 410) setState('expired')
        else if (e instanceof ApiError && e.status === 404) setState('missing')
        else {
          setError(e instanceof ApiError ? e.message : `Could not reach ${product.name}.`)
          setState('error')
        }
      })
    return () => {
      cancelled = true
    }
  }, [token, product.name])

  const me = session?.me ?? null
  const mismatch = !!me && !!info && me.email.toLowerCase() !== info.email.toLowerCase()
  const next = `/invite/${encodeURIComponent(token)}`

  async function join() {
    setBusy(true)
    setError(null)
    try {
      await api.acceptInvite(token)
      await session?.refresh()
      navigate('/', { replace: true })
    } catch (e) {
      if (e instanceof ApiError && e.status === 410) setState('expired')
      else setError(e instanceof ApiError ? e.message : 'Could not join the workspace.')
      setBusy(false)
    }
  }

  return (
    <div className="signin">
      <Card className="signin__card">
        <CardBody className="signin__body">
          <Wordmark size="lg" />
          {state === 'loading' && <Loading>Checking the invitation</Loading>}
          {state === 'expired' && (
            <>
              <p className="signin__tagline">This invite has expired.</p>
              <p className="signin__note">Invite links work once and for 7 days. Ask whoever invited you for a new one.</p>
            </>
          )}
          {state === 'missing' && (
            <>
              <p className="signin__tagline">This invite link is not valid.</p>
              <p className="signin__note">It may have been revoked, or copied incompletely.</p>
            </>
          )}
          {state === 'error' && <ErrorNote>{error}</ErrorNote>}
          {state === 'ok' && info && (
            <>
              <p className="signin__tagline">
                Join {info.workspace.name} on {product.name}
              </p>
              <p className="signin__note">
                <b>{info.invitedBy || 'Someone'}</b> invited <b>{info.email}</b> as {info.role === 'admin' ? 'an' : 'a'} <b>{info.role}</b>.
              </p>
              {!me && (
                <Button href={`/auth/login?next=${encodeURIComponent(next)}`} variant="primary" size="lg" block>
                  Continue with GitHub
                </Button>
              )}
              {me && mismatch && (
                <Notice tone="warn">
                  You are signed in as <b>{me.email}</b>, but this invitation is for <b>{info.email}</b>. Sign in with the GitHub account that uses that email, or ask for an invite to this one.
                </Notice>
              )}
              {me && !mismatch && (
                <Button variant="primary" size="lg" block loading={busy} onClick={() => void join()}>
                  Join {info.workspace.name}
                </Button>
              )}
              {me && mismatch && (
                <Button
                  variant="secondary"
                  block
                  onClick={async () => {
                    await session?.signOut()
                    window.location.href = `/auth/login?next=${encodeURIComponent(next)}`
                  }}
                >
                  Switch account
                </Button>
              )}
              {error && <ErrorNote>{error}</ErrorNote>}
            </>
          )}
        </CardBody>
      </Card>
    </div>
  )
}
