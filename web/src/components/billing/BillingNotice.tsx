import { Link } from 'react-router-dom'
import type { Billing } from '../../api/types'
import { Notice } from '../../ui/Feedback/Feedback'
import { usd } from '../../lib/billing'

/** The amber line on the board and in the wizard when the workspace is at its cap. */
export function CappedNotice({ billing }: { billing: Billing }) {
  if (!billing.configured || !['capped', 'payment_failed', 'cancelled', 'allowance', 'usage_stale'].includes(billing.status)) return null
  return (
    <Notice tone="warn">
      This workspace has a spending or payment restriction (cap: {usd(billing.capUSD)}). Apps and schedules are being paused. Resolve the restriction and resume under{' '}
      <Link to="/workspace#billing">Workspace settings → Billing</Link>.
    </Notice>
  )
}
