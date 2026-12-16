import type { Runtime, RuntimeChoice } from '../../api/types'
import { choiceFor, runtimeBlurb, runtimeLabel } from '../../lib/runtime'
import './RuntimePicker.css'

const ORDER: Runtime[] = ['static', 'serverless', 'container']

/**
 * The three ways an app can run, as radio cards (the wizard's "How it
 * runs", next to Website / Scheduled job). The detected one is tagged; an
 * option the repository cannot use is disabled with the reason under it.
 */
export function RuntimePicker({
  value,
  detected,
  choices,
  onChange,
  disabled,
  idPrefix = 'runtime',
}: {
  value: Runtime
  /** What detection picked; tagged "Detected". */
  detected?: Runtime | ''
  /** The API's table of what this repository can run as. */
  choices?: RuntimeChoice[]
  onChange: (r: Runtime) => void
  disabled?: boolean
  idPrefix?: string
}) {
  return (
    <div className="rtpick" role="radiogroup" aria-label="How it runs">
      {ORDER.map((r) => {
        const c = choiceFor(choices, r)
        const on = value === r
        return (
          <button
            key={r}
            type="button"
            id={`${idPrefix}-${r}`}
            role="radio"
            aria-checked={on}
            className={`rtpick__opt${on ? ' is-on' : ''}`}
            disabled={disabled || !c.ok}
            title={!c.ok ? c.reason : undefined}
            onClick={() => onChange(r)}
          >
            {detected === r && <span className="rtpick__tag">Detected</span>}
            <span className="rtpick__name">{runtimeLabel[r]}</span>
            <span className="rtpick__desc">{runtimeBlurb[r]}</span>
            {!c.ok && c.reason && <span className="rtpick__why">{c.reason}</span>}
          </button>
        )
      })}
    </div>
  )
}
