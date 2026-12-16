import type { Runtime, Tier } from '../../api/types'
import { SegmentedControl } from '../../ui/SegmentedControl/SegmentedControl'
import './Settings.css'

/** The same two tiers with the sentence that is true for the runtime. */
const tierHints: Record<'container' | 'serverless', Record<Tier, string>> = {
  container: { standard: 'Spot capacity, from $7/mo', reliable: 'On-demand, from $25/mo' },
  serverless: { standard: 'The first request after a quiet spell takes a second or two longer. Included.', reliable: 'One copy is kept warm, so no request waits. $11/mo' },
}

/** Standard or Reliable, with the line under each that is true for the runtime. Used in the wizard's Confirm step and Settings → Size. A static site has nothing to buy, so it gets a sentence instead. */
export function TierControl({ value, onChange, size = 'md', runtime = 'container' }: { value: Tier; onChange: (t: Tier) => void; size?: 'sm' | 'md'; runtime?: Runtime }) {
  if (runtime === 'static') return <span className="small dim">Static sites are served from the edge; there is no tier to choose.</span>
  const hints = tierHints[runtime]
  const tierOptions: { value: Tier; label: string; hint: string }[] = [
    { value: 'standard', label: 'Standard', hint: hints.standard },
    { value: 'reliable', label: 'Reliable', hint: hints.reliable },
  ]
  return (
    <div className="tier">
      <SegmentedControl ariaLabel="Tier" size={size} value={value} onChange={onChange} options={tierOptions.map((o) => ({ value: o.value, label: o.label }))} />
      <div className="tier__hints" aria-hidden="true">
        {tierOptions.map((o) => (
          <span key={o.value} className={`tier__hint${o.value === value ? ' is-on' : ''}`}>
            {o.label}: {o.hint}
          </span>
        ))}
      </div>
    </div>
  )
}
