// The one external script the UI loads: Stripe.js, and only on the screens
// that take a card (onboarding's Payment step and Billing's "Add a card").
// Stripe requires it to come from js.stripe.com, so the bundle never carries
// it; the README documents the exception to the no-external-scripts rule.
// Only the handful of calls the card form makes are typed here.

export type StripeElements = { create: (kind: 'payment', opts?: Record<string, unknown>) => { mount: (el: HTMLElement) => void; unmount: () => void } }
export type StripeSetupResult = { error?: { message?: string }; setupIntent?: { payment_method: string | { id: string } } }
export type Stripe = {
  elements: (opts: { clientSecret: string; appearance?: Record<string, unknown> }) => StripeElements
  confirmSetup: (opts: { elements: StripeElements; redirect: 'if_required' }) => Promise<StripeSetupResult>
}

declare global {
  interface Window {
    Stripe?: (key: string) => Stripe
  }
}

const SRC = 'https://js.stripe.com/v3/'
let loading: Promise<void> | null = null

/** Adds the Stripe.js script tag once and resolves when `window.Stripe` exists. */
export function loadStripe(): Promise<void> {
  if (window.Stripe) return Promise.resolve()
  if (loading) return loading
  loading = new Promise<void>((resolve, reject) => {
    const s = document.createElement('script')
    s.src = SRC
    s.async = true
    s.onload = () => (window.Stripe ? resolve() : reject(new Error('Stripe did not load.')))
    s.onerror = () => {
      loading = null
      reject(new Error('Could not load Stripe. Check your connection and try again.'))
    }
    document.head.appendChild(s)
  })
  return loading
}

/** A publishable key the mock API hands out; the card form shows a stand-in instead of Stripe Elements. */
export const isMockKey = (key: string) => key.startsWith('pk_mock')
