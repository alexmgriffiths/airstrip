import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, failure } from '../api/client'
import { OnboardingSteps, type OnboardingStepId } from '../components/onboarding/OnboardingSteps'
import { ConnectGitHubStep, FirstAppStep, PaymentStep } from '../components/onboarding/Steps'
import { useSession } from '../components/Session'
import { useOnboarding } from '../lib/onboarding'
import { useProduct } from '../lib/product'
import { ErrorNote, Loading } from '../ui/Feedback/Feedback'
import { useToast } from '../ui/Toast/Toast'
import '../components/onboarding/Onboarding.css'

/**
 * The guided first run: GitHub, then payment (when the platform bills), then
 * the first app. Each step is done when the workspace says so, not when a
 * button was pressed, so coming back after installing on GitHub just works.
 */
export function Welcome() {
  const { me } = useSession()
  const product = useProduct()
  const toast = useToast()
  const navigate = useNavigate()
  const ob = useOnboarding(me.workspace.id)
  const [refreshing, setRefreshing] = useState(false)
  // Which step is showing; follows what is unmet unless the person moved on by hand.
  const [manual, setManual] = useState<OnboardingStepId | null>(null)

  const paymentNeeded = !!ob.billing?.configured
  const githubDone = !!ob.github && !ob.githubUnmet
  const paymentDone = !!ob.billing && !ob.billingUnmet
  const auto: OnboardingStepId = !githubDone ? 'github' : !paymentDone ? 'payment' : 'app'
  // A step the person moved past by hand only holds while what it needs is still met.
  const current: OnboardingStepId = manual && !(manual !== 'github' && !githubDone) ? manual : auto

  const done: OnboardingStepId[] = ['signin', ...(githubDone ? (['github'] as OnboardingStepId[]) : []), ...(paymentDone && paymentNeeded ? (['payment'] as OnboardingStepId[]) : [])]

  return (
    <div className="page">
      <div className="welcome">
        <div className="welcome__hero">
          <h1>Welcome to {product.name}</h1>
          <p className="muted">Three short steps and {me.workspace.name} is ready to deploy.</p>
        </div>
        <OnboardingSteps current={current} done={done} paymentNeeded={paymentNeeded} />
        {ob.error && <ErrorNote>{ob.error}</ErrorNote>}
        {ob.loading && !ob.github && <Loading>Checking the workspace</Loading>}
        {ob.github && ob.billing && current === 'github' && (
          <ConnectGitHubStep
            status={ob.github}
            refreshing={refreshing}
            onRefresh={async () => {
              setRefreshing(true)
              try {
                await ob.reload()
              } finally {
                setRefreshing(false)
              }
            }}
            onNext={() => setManual(paymentNeeded ? 'payment' : 'app')}
          />
        )}
        {ob.github && ob.billing && current === 'payment' && (
          <PaymentStep
            billing={ob.billing}
            setupIntent={api.billingSetupIntent}
            onPaymentMethod={async (id) => {
              try {
                await api.billingPaymentMethod(id)
                toast.notify('Card saved.')
                await ob.reload()
              } catch (e) {
                toast.fail(failure(e, 'Could not save the card.'))
                throw e
              }
            }}
            onCap={async (cap) => {
              try {
                await api.setBillingCap(cap)
                await ob.reload()
              } catch (e) {
                toast.fail(failure(e, 'Could not set the cap.'))
              }
            }}
            onNext={() => setManual('app')}
          />
        )}
        {ob.github && ob.billing && current === 'app' && (
          <FirstAppStep
            onDismiss={() => {
              ob.dismiss()
              navigate('/')
            }}
            onCreate={() => {
              ob.dismiss()
              navigate('/new')
            }}
          />
        )}
      </div>
    </div>
  )
}
