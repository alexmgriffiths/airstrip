import type { Meta } from '../api/types'
import { RunwayStrip } from '../components/RunwayStrip'

export function SignIn({ meta }: { meta: Meta }) {
  const next = window.location.pathname + window.location.search
  const href = `/auth/login?next=${encodeURIComponent(next === '/' ? '/' : next)}`

  return (
    <div className="signin">
      <div className="card signin__card">
        <div className="wordmark" style={{ justifyContent: 'center', fontSize: 22 }}>
          <span className="wordmark__mark" aria-hidden="true" />
          Runway
        </div>
        <p className="muted" style={{ marginTop: 8 }}>
          Connect a GitHub repo. Get a URL. That's it.
        </p>
        <div className="signin__strip">
          <RunwayStrip status="live" legend={false} />
        </div>
        <a className="btn btn--primary btn--lg btn--block" href={href}>
          Continue with Google
        </a>
        <p className="signin__note">
          Sign in with your <b>@fufild.com</b> Google account. Other accounts can't get in.
        </p>
        {meta.stage && (
          <p className="signin__note">
            <span className="pill">{meta.stage}</span>
          </p>
        )}
      </div>
    </div>
  )
}
