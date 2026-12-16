import { useState } from 'react'
import type { Billing, GitHubStatus } from '../../api/types'
import { useProduct } from '../../lib/product'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardFooter, CardHeader } from '../../ui/Card/Card'
import { Notice } from '../../ui/Feedback/Feedback'
import { CAP_DEFAULT, usd } from '../../lib/billing'
import { CapSlider } from '../billing/CapSlider'
import { PaymentMethodForm } from '../billing/PaymentMethodForm'
import './Onboarding.css'

/** Step 2: install the GitHub App, then come back and refresh. */
export function ConnectGitHubStep({ status, onRefresh, refreshing, onNext }: { status: GitHubStatus; onRefresh: () => Promise<void>; refreshing?: boolean; onNext: () => void }) {
  const product = useProduct()
  const done = status.installations.length > 0
  return (
    <Card className="welcome__card">
      <CardHeader title="Connect GitHub" description={`${product.name} deploys from GitHub, so it needs its App installed where your code lives.`} />
      <CardBody>
        {done ? (
          <div className="welcome__done">
            Installed on {status.installations.map((i) => i.account).join(', ')} · {status.installations.reduce((n, i) => n + i.repos, 0)} repositories
          </div>
        ) : (
          <>
            <p>
              GitHub will ask which organization or account to install on and which repositories the App may see. Pick only the ones you want to deploy; nothing else on GitHub is visible to {product.name}. You can change the list on GitHub at any time.
            </p>
            {!status.installUrl && <Notice tone="warn">The GitHub App is not set up on this installation yet. Ask the {product.name} team.</Notice>}
          </>
        )}
      </CardBody>
      <CardFooter note={done ? 'You can add more organizations later under Workspace settings → GitHub.' : 'Come back here once GitHub says it is installed.'}>
        {/* Same tab, no target: GitHub sends the person back here afterwards. */}
        {!done && status.installUrl && (
          <Button href={status.installUrl} variant="primary">
            Install on GitHub
          </Button>
        )}
        {!done && (
          <Button onClick={() => void onRefresh()} loading={refreshing}>
            I've installed it
          </Button>
        )}
        {done && (
          <Button variant="primary" onClick={onNext}>
            Continue
          </Button>
        )}
      </CardFooter>
    </Card>
  )
}

/** Step 3: a card and a cap. Skipped entirely when the platform does not bill. */
export function PaymentStep({
  billing,
  setupIntent,
  onPaymentMethod,
  onCap,
  onNext,
}: {
  billing: Billing
  setupIntent: () => Promise<{ clientSecret: string }>
  onPaymentMethod: (id: string) => Promise<void>
  onCap: (capUSD: number) => Promise<void>
  onNext: () => void
}) {
  const product = useProduct()
  const [cap, setCap] = useState(billing.capUSD || CAP_DEFAULT)
  const [savingCap, setSavingCap] = useState(false)
  const done = billing.status === 'ok' || billing.status === 'exempt' || billing.status === 'capped'
  if (!billing.configured) {
    return (
      <Card className="welcome__card">
        <CardHeader title="Payment" description="Not needed here." />
        <CardBody>
          <p className="muted">This {product.name} installation does not charge for apps, so there is nothing to set up.</p>
        </CardBody>
        <CardFooter>
          <Button variant="primary" onClick={onNext}>
            Continue
          </Button>
        </CardFooter>
      </Card>
    )
  }
  return (
    <Card className="welcome__card">
      <CardHeader title="Payment" description={`Apps start at ${usd(billing.minimumUSD)} a month. Add a card, then choose the most you want to spend.`} />
      <CardBody>
        {done ? (
          <div className="welcome__done">
            {billing.paymentMethod ? `${billing.paymentMethod.brand} ···· ${billing.paymentMethod.last4} on file` : 'This workspace is not billed'}
          </div>
        ) : (
          <PaymentMethodForm publishableKey={billing.publishableKey} setupIntent={setupIntent} onSave={onPaymentMethod} saveLabel="Add card" />
        )}
        {billing.status !== 'exempt' && <CapSlider value={cap} onChange={setCap} />}
      </CardBody>
      <CardFooter note={`Minimum ${usd(billing.minimumUSD)} per month while the workspace has an app.`}>
        <Button
          variant="primary"
          disabled={!done}
          loading={savingCap}
          onClick={async () => {
            setSavingCap(true)
            try {
              if (billing.status !== 'exempt' && cap !== billing.capUSD) await onCap(cap)
              onNext()
            } finally {
              setSavingCap(false)
            }
          }}
        >
          Continue
        </Button>
      </CardFooter>
    </Card>
  )
}

/** Step 4: go make something. */
export function FirstAppStep({ onDismiss, onCreate }: { onDismiss: () => void; onCreate: () => void }) {
  const product = useProduct()
  return (
    <Card className="welcome__card">
      <CardHeader title="Create your first app" description={`Pick a repository, ${product.name} inspects it and fills in the build, and the first deployment starts as soon as you confirm.`} />
      <CardBody>
        <p className="muted">Pushes to the default branch deploy automatically from then on. Everything else (a database, Redis, storage, scheduled jobs, a custom domain) can be added from the app's Settings later.</p>
      </CardBody>
      <CardFooter note="You can come back to this page from the Apps board.">
        <Button variant="ghost" onClick={onDismiss}>
          Not now
        </Button>
        <Button variant="primary" size="lg" onClick={onCreate}>
          Create your first app
        </Button>
      </CardFooter>
    </Card>
  )
}
