import { useState } from 'react'
import { applyTheme, readTheme, type Theme } from '../../lib/theme'
import './ThemeToggle.css'

const OPTIONS: { value: Theme; label: string; glyph: string; title: string }[] = [
  { value: 'system', label: 'Auto', glyph: '◐', title: 'Follow the system setting' },
  { value: 'light', label: 'Light', glyph: '☀', title: 'Light' },
  { value: 'dark', label: 'Dark', glyph: '☾', title: 'Dark' },
]

/**
 * Auto / Light / Dark. Auto follows the OS; the other two stamp data-theme on
 * the document and are remembered in this browser.
 */
export function ThemeToggle({ value, onChange }: { value?: Theme; onChange?: (t: Theme) => void } = {}) {
  const [own, setOwn] = useState<Theme>(() => value ?? readTheme())
  const current = value ?? own
  const set = (t: Theme) => {
    applyTheme(t)
    setOwn(t)
    onChange?.(t)
  }
  return (
    <div className="theme" role="radiogroup" aria-label="Colour scheme">
      {OPTIONS.map((o) => (
        <button key={o.value} type="button" role="radio" aria-checked={current === o.value} className={`theme__btn${current === o.value ? ' is-on' : ''}`} title={o.title} onClick={() => set(o.value)}>
          <span aria-hidden="true">{o.glyph}</span>
          <span className="theme__label">{o.label}</span>
        </button>
      ))}
    </div>
  )
}
