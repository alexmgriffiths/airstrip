import './SegmentedControl.css'

export type Segment<T extends string> = { value: T; label: string; tone?: 'default' | 'danger' }

/** A named, mutually exclusive choice. The selected segment can carry a warning tone. */
export function SegmentedControl<T extends string>({
  value,
  onChange,
  options,
  ariaLabel,
  size = 'md',
  disabled,
}: {
  value: T
  onChange: (v: T) => void
  options: Segment<T>[]
  ariaLabel: string
  size?: 'sm' | 'md'
  /** Read only: the choice is still shown, but nothing can be picked. */
  disabled?: boolean
}) {
  return (
    <div className={`seg seg--${size}${disabled ? ' is-disabled' : ''}`} role="radiogroup" aria-label={ariaLabel}>
      {options.map((o) => {
        const on = o.value === value
        return (
          <button
            key={o.value}
            type="button"
            role="radio"
            aria-checked={on}
            aria-disabled={disabled || undefined}
            disabled={disabled}
            className={`seg__item${on ? ' is-on' : ''}${o.tone === 'danger' ? ' is-danger' : ''}`}
            onClick={() => onChange(o.value)}
          >
            {o.label}
          </button>
        )
      })}
    </div>
  )
}
