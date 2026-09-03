import type { ReactNode } from 'react'
import { Button } from '../Button/Button'
import './ErrorScreen.css'

/**
 * What a person sees when a screen throws. Says what happened in plain
 * words, offers a way out, and keeps the technical detail one click away
 * for whoever is debugging.
 */
export function ErrorScreen({
  title = 'Something went wrong on this screen',
  message = 'The rest of Runway is fine. Reloading usually clears it; if it keeps happening, tell an admin what you were doing.',
  detail,
  actions,
  compact,
}: {
  title?: string
  message?: ReactNode
  /** Error message and stack, shown collapsed. */
  detail?: string
  actions?: ReactNode
  compact?: boolean
}) {
  return (
    <div className={`errscreen${compact ? ' errscreen--compact' : ''}`} role="alert">
      <div className="errscreen__mark" aria-hidden="true">
        !
      </div>
      <h2 className="errscreen__title">{title}</h2>
      <p className="errscreen__msg">{message}</p>
      <div className="errscreen__actions">
        {actions ?? (
          <>
            <Button variant="primary" onClick={() => window.location.reload()}>
              Reload
            </Button>
            <Button to="/">Back to apps</Button>
          </>
        )}
      </div>
      {detail && (
        <details className="errscreen__detail">
          <summary>Technical detail</summary>
          <pre>{detail}</pre>
        </details>
      )}
    </div>
  )
}
