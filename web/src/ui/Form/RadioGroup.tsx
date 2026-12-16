import type { ReactNode } from 'react'
import './Form.css'

export type RadioOption<T extends string> = { value: T; label: ReactNode; hint?: ReactNode; disabled?: boolean }

/** A vertical list of choices, each with a one-line explanation. */
export function RadioGroup<T extends string>({ name, value, onChange, options, ariaLabel }: { name: string; value: T; onChange: (v: T) => void; options: RadioOption<T>[]; ariaLabel: string }) {
  return (
    <div className="radios" role="radiogroup" aria-label={ariaLabel}>
      {options.map((o) => (
        <label key={o.value} className={`radio${o.disabled ? ' is-disabled' : ''}`}>
          <input type="radio" name={name} value={o.value} checked={o.value === value} disabled={o.disabled} onChange={() => onChange(o.value)} />
          <span className="radio__dot" aria-hidden="true" />
          <span className="radio__text">
            <span className="radio__label">{o.label}</span>
            {o.hint && <span className="field__hint">{o.hint}</span>}
          </span>
        </label>
      ))}
    </div>
  )
}
