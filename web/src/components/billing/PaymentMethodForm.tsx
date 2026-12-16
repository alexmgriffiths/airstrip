import { useEffect, useRef, useState } from 'react'
import { useProduct } from '../../lib/product'
import { isMockKey, loadStripe, type Stripe, type StripeElements } from '../../lib/stripe'
import { Button } from '../../ui/Button/Button'
import { ErrorNote, Loading } from '../../ui/Feedback/Feedback'
import { Field } from '../../ui/Form/Field'
import { Input } from '../../ui/Form/Input'
import './Billing.css'

/**
 * The card form, shared by onboarding's Payment step and Billing's "Add a
 * card". Stripe Elements does the typing and the tokenizing: the control
 * plane hands out a SetupIntent, the browser confirms it with Stripe, and
 * only the resulting payment method id goes back. With the mock API's
 * `pk_mock…` key there is no Stripe to talk to, so a stand-in card is shown.
 */
export function PaymentMethodForm({
  publishableKey,
  setupIntent,
  onSave,
  saveLabel = 'Save card',
  onCancel,
}: {
  publishableKey: string
  setupIntent: () => Promise<{ clientSecret: string }>
  onSave: (paymentMethodId: string) => Promise<void>
  saveLabel?: string
  onCancel?: () => void
}) {
  const product = useProduct()
  const mock = isMockKey(publishableKey)
  const mountRef = useRef<HTMLDivElement>(null)
  const stripe = useRef<Stripe | null>(null)
  const elements = useRef<StripeElements | null>(null)
  const [ready, setReady] = useState(mock)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (mock) return
    let cancelled = false
    let mounted: ReturnType<StripeElements['create']> | null = null
    ;(async () => {
      try {
        const [, intent] = await Promise.all([loadStripe(), setupIntent()])
        if (cancelled || !window.Stripe || !mountRef.current) return
        stripe.current = window.Stripe(publishableKey)
        elements.current = stripe.current.elements({ clientSecret: intent.clientSecret, appearance: { theme: document.documentElement.dataset.theme === 'dark' ? 'night' : 'stripe' } })
        mounted = elements.current.create('payment', { layout: 'tabs' })
        mounted.mount(mountRef.current)
        setReady(true)
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : 'Could not start the card form.')
      }
    })()
    return () => {
      cancelled = true
      mounted?.unmount()
    }
  }, [mock, publishableKey, setupIntent])

  async function save() {
    setBusy(true)
    setError(null)
    try {
      let id = 'pm_mock_visa'
      if (!mock) {
        if (!stripe.current || !elements.current) throw new Error('The card form is not ready yet.')
        const r = await stripe.current.confirmSetup({ elements: elements.current, redirect: 'if_required' })
        if (r.error) throw new Error(r.error.message || 'Stripe could not save the card.')
        const pm = r.setupIntent?.payment_method
        id = typeof pm === 'string' ? pm : (pm?.id ?? '')
        if (!id) throw new Error('Stripe returned no payment method.')
      }
      await onSave(id)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not save the card.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="payform stack">
      {mock ? (
        <div className="payform__mock stack stack--sm">
          <Field label="Card number" hint="A stand-in for Stripe's card form: nothing here is charged." htmlFor="mock-card">
            <Input id="mock-card" mono value="4242 4242 4242 4242" readOnly />
          </Field>
          <div className="grid-2">
            <Field label="Expires" htmlFor="mock-exp">
              <Input id="mock-exp" mono value="08 / 29" readOnly />
            </Field>
            <Field label="CVC" htmlFor="mock-cvc">
              <Input id="mock-cvc" mono value="123" readOnly />
            </Field>
          </div>
        </div>
      ) : (
        <>
          {!ready && !error && <Loading>Loading the card form</Loading>}
          <div ref={mountRef} className="payform__stripe" />
        </>
      )}
      {error && <ErrorNote>{error}</ErrorNote>}
      <div className="row" style={{ gap: 8 }}>
        <Button variant="primary" onClick={() => void save()} loading={busy} disabled={!ready}>
          {saveLabel}
        </Button>
        {onCancel && (
          <Button variant="ghost" onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        )}
        <span className="small dim">Handled by Stripe; the card number never reaches {product.name}.</span>
      </div>
    </div>
  )
}
