import { CAP_MAX, CAP_MIN, usd } from '../../lib/billing'
import { useProduct } from '../../lib/product'
import { Slider } from '../../ui/Form/Slider'
import './Billing.css'

/**
 * The monthly spending cap starts at the contract minimum, in $5 steps.
 * The sentence under it
 * says what happens at the cap, because that is the whole point of having one.
 */
export function CapSlider({ value, onChange, disabled, minimum = CAP_MIN }: { value: number; onChange: (v: number) => void; disabled?: boolean; minimum?: number }) {
  const { name } = useProduct()
  return (
    <div className="cap">
      <div className="cap__row">
        <span className="cap__label">Monthly cap</span>
        <Slider aria-label="Monthly spending cap in dollars" value={value} onChange={onChange} min={Math.max(CAP_MIN, minimum)} max={CAP_MAX} step={5} format={(n) => usd(n)} disabled={disabled} />
      </div>
      <p className="cap__note">
        Deployments are blocked and running workloads pause when recorded usage reaches the limit.
        {value >= CAP_MAX && ` ${usd(CAP_MAX)} is the highest cap you can set here; ask the ${name} team to go above it.`}
      </p>
    </div>
  )
}
