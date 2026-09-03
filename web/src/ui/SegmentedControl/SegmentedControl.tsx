import './SegmentedControl.css'

export type Segment<T extends string> = { value: T; label: string; tone?: 'default' | 'danger' }

/** A named, mutually exclusive choice. The selected segment can carry a warning tone. */
export function SegmentedControl<T extends string>({
  value,
  onChange,
  options,
  ariaLabel,
  size = 'md',
}: {
  value: T
  onChange: (v: T) => void
  options: Segment<T>[]
  ariaLabel: string
  size?: 'sm' | 'md'
}) {
  return (
    <div className={`seg seg--${size}`} role="radiogroup" aria-label={ariaLabel}>
      {options.map((o) => {
        const on = o.value === value
        return (
          <button
            key={o.value}
            type="button"
            role="radio"
            aria-checked={on}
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
