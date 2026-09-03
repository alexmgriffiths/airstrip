import type { Meta } from '../api/types'
import { Button } from '../ui/Button/Button'
import { Card, CardBody } from '../ui/Card/Card'
import { Chip } from '../ui/Chip/Chip'
import { Wordmark } from '../ui/Identity/Identity'
import './SignIn.css'

export function SignIn({ meta }: { meta: Meta }) {
  const next = window.location.pathname + window.location.search
  const href = `/auth/login?next=${encodeURIComponent(next === '/' ? '/' : next)}`
  const domain = meta.githubOrg === 'fufild' || !meta.githubOrg ? 'fufild.com' : `${meta.githubOrg}.com`

  return (
    <div className="signin">
      <Card className="signin__card">
        <CardBody className="signin__body">
          <Wordmark size="lg" />
          <p className="signin__tagline">Connect a GitHub repo. Get a URL.</p>
          <p className="muted small signin__blurb">
            Runway builds it, hosts it in the sandbox account, and keeps it inside the guardrails. No AWS console, no
            tickets.
          </p>
          <Button href={href} variant="primary" size="lg" block>
            Continue with Google
          </Button>
          <p className="signin__note">
            Use your <strong>@{domain}</strong> Google account. Other accounts can't get in.
          </p>
          {meta.stage && (
            <div className="signin__stage">
              <Chip mono>{meta.stage}</Chip>
              <span className="dim small">not for production data</span>
            </div>
          )}
        </CardBody>
      </Card>
    </div>
  )
}
