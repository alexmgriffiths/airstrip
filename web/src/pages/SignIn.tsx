import type { Meta } from '../api/types'
import { usePageTitle, useProduct } from '../lib/product'
import { Button } from '../ui/Button/Button'
import { Card, CardBody } from '../ui/Card/Card'
import { Wordmark } from '../ui/Identity/Identity'
import './SignIn.css'

/** One button. The product deploys from GitHub, so GitHub is the identity too. */
export function SignIn(_props: { meta: Meta }) {
  const { name } = useProduct()
  usePageTitle('Sign in')
  const next = window.location.pathname + window.location.search
  const href = `/auth/login?next=${encodeURIComponent(next === '/' ? '/' : next)}`

  return (
    <div className="signin">
      <Card className="signin__card">
        <CardBody className="signin__body">
          <Wordmark size="lg" />
          <p className="signin__tagline">Sign in to {name}</p>
          <Button href={href} variant="primary" size="lg" block>
            Continue with GitHub
          </Button>
          <p className="signin__note">{name} deploys from GitHub, so it signs in with it too.</p>
        </CardBody>
      </Card>
    </div>
  )
}
