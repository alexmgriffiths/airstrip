import type { InputHTMLAttributes } from 'react'
import './Form.css'

/** A range input with the current value read out beside it. */
export function Slider({ value, onChange, min, max, step = 1, format = (v) => String(v), className, ...rest }: { value: number; onChange: (v: number) => void; min: number; max: number; step?: number; format?: (v: number) => string } & Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange' | 'min' | 'max' | 'step' | 'type'>) {
  const pct = ((value - min) / (max - min)) * 100
  return (
    <div className={['slider', className ?? ''].filter(Boolean).join(' ')}>
      <input type="range" min={min} max={max} step={step} value={value} onChange={(e) => onChange(Number(e.target.value))} style={{ '--slider-pct': `${pct}%` } as React.CSSProperties} {...rest} />
      <output className="slider__value mono">{format(value)}</output>
    </div>
  )
}
