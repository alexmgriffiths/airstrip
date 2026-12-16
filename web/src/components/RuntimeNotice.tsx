import { Link } from 'react-router-dom'
import type { App } from '../api/types'
import { Button } from '../ui/Button/Button'
import { Notice } from '../ui/Feedback/Feedback'

/**
 * The banner under the header after a deployment moved the app to a
 * container because its repository now needs a server. Stays until
 * someone dismisses it: the cost changed without anyone choosing it.
 */
export function RuntimeNotice({ app, onDismiss }: { app: App; onDismiss: () => Promise<void> }) {
  return (
    <div className="page" style={{ paddingBottom: 0 }}>
      <Notice tone="warn">
        <span className="row row--between row--wrap" style={{ gap: 12, width: '100%' }}>
          <span>
            <b>This app now runs as a container.</b> {app.runtimeNotice.replace(/^This app now runs as a container\.\s*/, '')}{' '}
            <Link to={`/apps/${app.name}/settings#build`} className="link">
              Settings
            </Link>
          </span>
          <Button size="sm" variant="ghost" onClick={() => void onDismiss()} aria-label="Dismiss">
            Dismiss
          </Button>
        </span>
      </Notice>
    </div>
  )
}
