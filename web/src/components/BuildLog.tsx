import { api } from '../api/client'
import type { Deployment } from '../api/types'
import { usePoll } from '../lib/usePoll'
import { ErrorNote, Loading, Notice } from '../ui/Feedback/Feedback'
import { LogPanel } from '../ui/LogPanel/LogPanel'

/**
 * The CodeBuild log for one deployment, polled while the build runs. A
 * deployment that reused an image (rollback, settings redeploy, Redis flush)
 * never built, so it says that instead of showing an empty terminal.
 */
export function BuildLog({ appName, deployment }: { appName: string; deployment: Deployment }) {
  const skipped = deployment.buildStatus === 'skipped'
  const building = deployment.buildStatus === 'pending' || deployment.buildStatus === 'running'
  const { data, error, loading } = usePoll(() => (skipped ? Promise.resolve({ lines: [], nextSince: null }) : api.buildLogs(appName, deployment.number)), {
    intervalMs: 3_000,
    active: building,
    deps: [appName, deployment.number, building, skipped],
  })
  if (skipped) {
    return (
      <Notice>
        No build for this deployment: it reused the image already built for <span className="mono">{deployment.commitSha.slice(0, 7)}</span> and only
        restarted the app.
      </Notice>
    )
  }
  if (error) return <ErrorNote>{error}</ErrorNote>
  if (loading && !data) return <Loading>Fetching build log</Loading>
  return (
    <LogPanel
      lines={data?.lines ?? []}
      live={building}
      maxHeight={420}
      empty={building ? 'Waiting for the build to start…' : 'The build log has expired or could not be read. Build logs are kept for two weeks.'}
    />
  )
}
