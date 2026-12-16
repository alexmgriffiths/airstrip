import type { ReactNode } from 'react'
import { useProduct } from '../../lib/product'
import { Button } from '../Button/Button'
import './ErrorScreen.css'

/**
 * What a person sees when a screen throws. Says what happened in plain
 * words, offers a way out, and keeps the technical detail one click away
 * for whoever is debugging.
 */
export function ErrorScreen({
  title = 'Something went wrong on this screen',
  message,
  detail,
  reference,
  actions,
  compact,
}: {
  title?: string
  message?: ReactNode
  /** Error message and stack, shown collapsed. */
  detail?: string
  /** The trace id this error was recorded under, for a person to quote to support. */
  reference?: string
  actions?: ReactNode
  compact?: boolean
}) {
  const { name } = useProduct()
  const msg = message ?? `The rest of ${name} is fine. Reloading usually clears it; if it keeps happening, tell an admin what you were doing.`
  return (
    <div className={`errscreen${compact ? ' errscreen--compact' : ''}`} role="alert">
      <div className="errscreen__mark" aria-hidden="true">
        !
      </div>
      <h2 className="errscreen__title">{title}</h2>
      <p className="errscreen__msg">{msg}</p>
      {reference && (
        <p className="errscreen__ref">
          Reference: <code>{reference}</code>
        </p>
      )}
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
