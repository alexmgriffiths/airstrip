import { api } from '../api/client'
import type { Deployment } from '../api/types'
import { usePoll } from '../lib/usePoll'
import { ErrorNote, Loading } from '../ui/Feedback/Feedback'
import { LogPanel } from '../ui/LogPanel/LogPanel'

/** The CodeBuild log for one deployment, polled while the build runs. */
export function BuildLog({ appName, deployment }: { appName: string; deployment: Deployment }) {
  const building = deployment.buildStatus === 'pending' || deployment.buildStatus === 'running'
  const { data, error, loading } = usePoll(() => api.buildLogs(appName, deployment.number), {
    intervalMs: 3_000,
    active: building,
    deps: [appName, deployment.number, building],
  })
  if (error) return <ErrorNote>{error}</ErrorNote>
  if (loading && !data) return <Loading>Fetching build log</Loading>
  return (
    <LogPanel
      lines={data?.lines ?? []}
      live={building}
      maxHeight={420}
      empty={building ? 'Waiting for the build to start…' : 'No build output was recorded.'}
    />
  )
}
