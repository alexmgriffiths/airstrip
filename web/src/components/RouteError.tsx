import { useMemo } from 'react'
import { isRouteErrorResponse, useRouteError } from 'react-router-dom'
import { ApiError } from '../api/client'
import { useProduct } from '../lib/product'
import { recordException } from '../lib/telemetry'
import { Button } from '../ui/Button/Button'
import { ErrorScreen } from '../ui/ErrorScreen/ErrorScreen'

/**
 * The router's error element. Renders inside whatever layout is above the
 * failing route, so a crash in one tab keeps the top bar and the other tabs
 * usable. Route responses (404-style) get a plainer message than crashes.
 */
export function RouteError() {
  const err = useRouteError()
  const { name } = useProduct()
  // An API error already has the control plane's trace id; anything else gets its own error span
  // (recorded once per error object, so re-renders do not open more).
  const reference = useMemo(() => {
    if (err instanceof ApiError) return err.traceId ?? undefined
    if (isRouteErrorResponse(err)) return undefined
    return recordException(err) ?? undefined
  }, [err])

  if (isRouteErrorResponse(err)) {
    return (
      <div className="page page--narrow">
        <ErrorScreen
          title={err.status === 404 ? 'Nothing here' : `Request failed (${err.status})`}
          message={err.status === 404 ? `That address doesn't match anything in ${name}.` : err.statusText || 'The page could not be loaded.'}
          actions={<Button to="/">Back to apps</Button>}
        />
      </div>
    )
  }

  const detail = err instanceof Error ? `${err.name}: ${err.message}\n${err.stack ?? ''}`.trim() : err ? String(err) : undefined
  return (
    <div className="page page--narrow">
      <ErrorScreen detail={detail} reference={reference} />
    </div>
  )
}
