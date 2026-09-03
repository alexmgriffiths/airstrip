import { isRouteErrorResponse, useRouteError } from 'react-router-dom'
import { Button } from '../ui/Button/Button'
import { ErrorScreen } from '../ui/ErrorScreen/ErrorScreen'

/**
 * The router's error element. Renders inside whatever layout is above the
 * failing route, so a crash in one tab keeps the top bar and the other tabs
 * usable. Route responses (404-style) get a plainer message than crashes.
 */
export function RouteError() {
  const err = useRouteError()

  if (isRouteErrorResponse(err)) {
    return (
      <div className="page page--narrow">
        <ErrorScreen
          title={err.status === 404 ? 'Nothing here' : `Request failed (${err.status})`}
          message={err.status === 404 ? "That address doesn't match anything in Runway." : err.statusText || 'The page could not be loaded.'}
          actions={<Button to="/">Back to apps</Button>}
        />
      </div>
    )
  }

  const detail = err instanceof Error ? `${err.name}: ${err.message}\n${err.stack ?? ''}`.trim() : err ? String(err) : undefined
  return (
    <div className="page page--narrow">
      <ErrorScreen detail={detail} />
    </div>
  )
}
