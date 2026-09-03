import './Steps.css'

/**
 * Wizard progress: a short ordered list where order is the information.
 * `current` is zero-based; earlier steps read as done.
 */
export function Steps({ steps, current }: { steps: string[]; current: number }) {
  return (
    <ol className="steps" aria-label="Progress">
      {steps.map((s, i) => {
        const state = i < current ? 'done' : i === current ? 'now' : 'todo'
        return (
          <li key={s} className={`steps__step is-${state}`} aria-current={state === 'now' ? 'step' : undefined}>
            <span className="steps__n" aria-hidden="true">
              {state === 'done' ? '✓' : i + 1}
            </span>
            <span className="steps__label">{s}</span>
            {i < steps.length - 1 && <span className="steps__line" aria-hidden="true" />}
          </li>
        )
      })}
    </ol>
  )
}
