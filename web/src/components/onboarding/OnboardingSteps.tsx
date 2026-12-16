import type { Step, StepState } from '../../ui/DeployStepper/DeployStepper'
import '../../ui/DeployStepper/DeployStepper.css'
import './Onboarding.css'

export type OnboardingStepId = 'signin' | 'github' | 'payment' | 'app'

/**
 * The welcome flow's header, drawn with the deployment stepper's styling so
 * it reads the same way: what is done, what is now, what is next. Payment is
 * "skipped" when the platform does not bill.
 */
export function OnboardingSteps({ current, done, paymentNeeded }: { current: OnboardingStepId; done: OnboardingStepId[]; paymentNeeded: boolean }) {
  const order: { id: OnboardingStepId; label: string }[] = [
    { id: 'signin', label: 'Sign in' },
    { id: 'github', label: 'Connect GitHub' },
    { id: 'payment', label: 'Payment' },
    { id: 'app', label: 'First app' },
  ]
  const steps: Step[] = order.map((s) => {
    let state: StepState = 'pending'
    if (s.id === 'payment' && !paymentNeeded) state = 'skipped'
    else if (done.includes(s.id)) state = 'done'
    else if (s.id === current) state = 'now'
    return { label: s.label, state, detail: s.id === 'payment' && !paymentNeeded ? 'Payment · not needed' : undefined }
  })
  return (
    <ol className="stepper welcome__steps" aria-label="Setup progress">
      {steps.map((s, i) => (
        <li key={s.label} className={`stepper__step is-${s.state}`} aria-current={s.state === 'now' ? 'step' : undefined}>
          <span className="stepper__node" aria-hidden="true">
            {s.state === 'done' ? '✓' : s.state === 'skipped' ? '–' : i + 1}
          </span>
          <span className="stepper__label">{s.detail ?? s.label}</span>
          {i < steps.length - 1 && <span className={`stepper__line${s.state === 'done' || s.state === 'skipped' ? ' is-done' : ''}`} aria-hidden="true" />}
        </li>
      ))}
    </ol>
  )
}
