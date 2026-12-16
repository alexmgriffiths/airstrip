import { useState } from 'react'
import type { Billing } from '../../api/types'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardFooter, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { Drawer } from '../../ui/Drawer/Drawer'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonText } from '../../ui/Skeleton/Skeleton'
import { usd, usageLabel, usageQuantity } from '../../lib/billing'
import { CapSlider } from '../billing/CapSlider'
import { PaymentMethodForm } from '../billing/PaymentMethodForm'
import '../billing/Billing.css'

const statusChip: Record<Billing['status'], { tone: 'ok' | 'warn' | 'bad' | 'neutral'; label: string }> = {
  allowance: {tone:'warn',label:'Allowance reached'},
  usage_stale: {tone:'warn',label:'Reporting delayed'},
  payment_failed: { tone: 'bad', label: 'Payment needed' },
  cancelled: { tone: 'warn', label: 'Cancelled' },
  ok: { tone: 'ok', label: 'Active' },
  no_card: { tone: 'bad', label: 'No card' },
  capped: { tone: 'warn', label: 'At the cap' },
  exempt: { tone: 'neutral', label: 'Not billed' },
}

/**
 * The card on file, the monthly cap, and this month so far. The card form is
 * the same Stripe Elements form onboarding uses, opened in a drawer.
 */
export function BillingCard({
  billing,
  loading,
  error,
  canEdit,
  setupIntent,
  onPaymentMethod,
  onCap,
  onOverages,
  onResume,
  onCancel,
}: {
  billing: Billing | null
  loading?: boolean
  error?: string | null
  canEdit: boolean
  setupIntent: () => Promise<{ clientSecret: string }>
  onPaymentMethod: (id: string) => Promise<void>
  onCap: (capUSD: number) => Promise<void>
  onOverages?: (enabled: boolean) => Promise<void>
  onResume?: () => Promise<void>
  onCancel?: () => Promise<void>
}) {
  const [cap, setCap] = useState(billing?.capUSD ?? 25)
  const [saving, setSaving] = useState(false)
  const [drawer, setDrawer] = useState(false)
  // A fresh answer from the API (a save, a poll) resets the slider to what is stored.
  const [base, setBase] = useState(billing?.capUSD)
  if (billing && billing.capUSD !== base) {
    setBase(billing.capUSD)
    setCap(billing.capUSD)
  }

  if (billing && !billing.configured) {
    return (
      <Card id="billing" className="settings-card">
        <CardHeader title="Billing" description="Not needed here." actions={<Chip>Not billed</Chip>} />
        <CardBody>
          <p className="small muted">This installation does not charge for apps, so there is no card to add and no cap to set.</p>
        </CardBody>
      </Card>
    )
  }

  const pm = billing?.paymentMethod ?? null
  const dirty = !!billing && cap !== billing.capUSD
  return (
    <Card id="billing" className="settings-card">
      <CardHeader
        title="Billing"
        description="Review usage, invoices and the spending limit for this workspace."
        actions={billing && <Chip tone={statusChip[billing.status].tone}>{statusChip[billing.status].label}</Chip>}
      />
      <CardBody className="stack stack--lg">
        {error && <ErrorNote>{error}</ErrorNote>}
        {loading && !billing && <SkeletonText lines={4} />}
        {billing && (
          <>
            <div className="stack stack--sm">
              <span className="eyebrow">Payment method</span>
              {pm ? (
                <div className="paycard">
                  <span className="paycard__brand">{pm.brand}</span>
                  <span className="paycard__num mono">···· {pm.last4}</span>
                  <span className="paycard__exp">
                    exp {String(pm.expMonth).padStart(2, '0')}/{String(pm.expYear).slice(-2)}
                  </span>
                  {canEdit && (
                    <Button size="sm" variant="ghost" onClick={() => setDrawer(true)} className="grow" style={{ marginLeft: 'auto' }}>
                      Replace
                    </Button>
                  )}
                </div>
              ) : (
                <div className="row row--wrap" style={{ gap: 10 }}>
                  <span className="small muted">{billing.status === 'exempt' ? 'None, and none needed: this workspace is not billed.' : 'No card yet. Deployments need one.'}</span>
                  {canEdit && billing.status !== 'exempt' && (
                    <Button size="sm" variant="primary" onClick={() => setDrawer(true)}>
                      Add a card
                    </Button>
                  )}
                </div>
              )}
            </div>
            {billing.suspendedReason && <p role="status">This workspace is paused ({billing.suspendedReason.replaceAll('_', ' ')}). {billing.suspendedReason === 'payment_failed' ? 'Payment restores service automatically once all restrictions are resolved.' : 'Resolve the restriction, then resume.'} Desired app sizes and schedules are preserved.</p>}
            {!billing.collectionEnabled && <p className="small muted">Invoice collection is not enabled on this installation. Usage shown here is an estimate.</p>}
            <label className="row"><input type="checkbox" checked={billing.allowOverages ?? false} disabled={!canEdit || saving || !onOverages} onChange={async (event) => {
              setSaving(true)
              try { await onOverages?.(event.target.checked) } finally { setSaving(false) }
            }} />Allow usage beyond the included monthly credit</label>
            <p className="small muted">{billing.allowOverages ? 'Additional usage is billed up to your spending limit.' : `Workloads pause when recorded usage reaches the ${usd(billing.minimumUSD)} included credit. Previously authorized usage remains payable.`}</p>
            <CapSlider value={cap} onChange={setCap} disabled={!canEdit} minimum={billing.minimumUSD} />
            {!billing.allowOverages && <p className="small muted">The cap applies only after you enable overages.</p>}
            <div className="billing-facts">
              <div>
                <span className="l">This month so far</span>
                <span className="v">{usd(billing.monthToDateUSD, true)}</span>
              </div>
              <div>
                <span className="l">Stopping threshold</span>
                <span className="v">{usd(billing.allowOverages ? billing.capUSD : billing.minimumUSD)}</span>
              </div>
              <div>
                <span className="l">Minimum</span>
                <span className="v">{usd(billing.minimumUSD)} / month</span>
              </div>
            </div>
            <p className="small muted">Each active calendar month costs at least {usd(billing.minimumUSD)}, including {usd(billing.minimumUSD)} of compute usage. Partial active months have the full minimum; inactive months have no minimum. Container charges follow the applied CPU, memory and instance allocation. Reliable serverless warming is also charged. Failed replacements and temporary deployment overlap are covered by Airstrip.</p>
            <p className="small muted">Reporting delays and work already in progress can exceed the stopping threshold; usage outside the authorized limit is absorbed by the platform. Stored data remains after suspension. Failed payments pause workloads immediately.</p>
            <p className="small muted">Recorded resource usage: {usd(billing.usageUSD ?? billing.monthToDateUSD, true)} before included credit and spending protection.</p>
            {(billing.freshness ?? []).map((item) => <p className="small muted" key={item.source}>Provider reporting for {item.source}: {item.observedUntil ? `through ${new Date(item.observedUntil).toLocaleString()}` : 'awaiting the first report'} ({item.status}). Compute accounting updates every minute.</p>)}
            <div className="stack stack--sm">
              <span className="eyebrow">Usage this month</span>
              {(billing.usage ?? []).filter((line) => line.metric !== 'app_seconds' && !billing.allowances?.[line.metric]).map((line) => <div key={line.metric} className="row row--wrap"><span>{usageLabel(line.metric)}</span><span>{usageQuantity(line.metric, line.quantity)}</span><span>{line.unpriced ? 'Not charged' : usd(line.amountUSD, true)}</span></div>)}
              {Object.keys(billing.allowances ?? {}).length > 0 && <>
                <span className="eyebrow">Included monthly allowances</span>
                <p className="small muted">These limits remain in place when monetary overages are enabled. Reaching any recorded allowance pauses the workspace. Object storage measures accumulated size over time, not a maximum upload size.</p>
                {Object.entries(billing.allowances ?? {}).map(([metric, limit]) => <div key={metric} className="row row--wrap"><span>{usageLabel(metric)}</span><span>{usageQuantity(metric, (billing.usage ?? []).find((line) => line.metric === metric)?.quantity ?? 0)} / {usageQuantity(metric, limit)}</span></div>)}
              </>}
              <span className="eyebrow">Invoices</span>
              {(billing.invoices ?? []).length === 0 && <span className="small muted">No invoices yet.</span>}
              {(billing.invoices ?? []).map((invoice) => <div key={invoice.id} className="row row--wrap"><span>{new Date(invoice.periodStart).toLocaleDateString(undefined, { month: 'long', year: 'numeric', timeZone: 'UTC' })}</span><span>{usd(invoice.amountCents / 100, true)} · {invoice.status.replaceAll('_', ' ')}</span>{invoice.hostedURL && <a href={invoice.hostedURL} target="_blank" rel="noreferrer">View or pay invoice</a>}</div>)}
              {canEdit && billing.suspendedReason && onResume && <Button disabled={saving} onClick={async () => { setSaving(true); try { await onResume() } finally { setSaving(false) } }}>Resume workspace</Button>}
              {canEdit && !billing.suspendedReason && onCancel && <Button variant="ghost" disabled={saving} onClick={async () => { if (!window.confirm('Pause all apps and schedules? Accrued usage remains payable and stored data is retained.')) return; setSaving(true); try { await onCancel() } finally { setSaving(false) } }}>Cancel and pause workspace</Button>}
            </div>
          </>
        )}
      </CardBody>
      {billing && canEdit && (
        <CardFooter note={dirty ? `Cap changes from ${usd(billing.capUSD)} to ${usd(cap)}.` : 'The controller checks the cap every minute.'}>
          {dirty && (
            <Button variant="ghost" size="sm" onClick={() => setCap(billing.capUSD)} disabled={saving}>
              Discard
            </Button>
          )}
          <Button
            variant="primary"
            size="sm"
            disabled={!dirty}
            loading={saving}
            onClick={async () => {
              setSaving(true)
              try {
                await onCap(cap)
              } finally {
                setSaving(false)
              }
            }}
          >
            Save cap
          </Button>
        </CardFooter>
      )}
      <Drawer open={drawer} onClose={() => setDrawer(false)} title={pm ? 'Replace the card' : 'Add a card'} height="min(520px, 80vh)">
        {billing && (
          <PaymentMethodForm
            publishableKey={billing.publishableKey}
            setupIntent={setupIntent}
            onSave={async (id) => {
              await onPaymentMethod(id)
              setDrawer(false)
            }}
            onCancel={() => setDrawer(false)}
          />
        )}
      </Drawer>
    </Card>
  )
}
