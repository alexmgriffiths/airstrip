import { api } from '../../api/client'
import { RunsTable } from '../../components/RunsTable'
import { usePoll } from '../../lib/usePoll'
import { Card, CardHeader } from '../../ui/Card/Card'
import { EmptyState, ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { useApp } from '../AppDetail'

/** A job app's run history: this app is the job, so there is no job column. */
export function Runs() {
  const { app } = useApp()
  const runs = usePoll(() => api.jobRuns(app.name, 50), { intervalMs: 8_000, active: true, deps: [app.name] })
  return (
    <div className="stack stack--lg">
      <p className="muted small">
        Every time this app ran, newest first, for the last 30 days. Each run's output is under Logs. Runs {app.job?.scheduleText ?? 'on its schedule'}; a run that
        outlives its time limit is stopped.
      </p>
      {runs.error && <ErrorNote>{runs.error}</ErrorNote>}
      {runs.loading && !runs.data && <SkeletonTable rows={5} cols={5} />}
      {runs.data && runs.data.length === 0 && (
        <EmptyState compact title="Not run yet" body="The first run happens on the schedule, or press Run now in the header to try it right away." />
      )}
      {runs.data && runs.data.length > 0 && (
        <Card className={runs.refreshing ? 'is-stale' : undefined}>
          <CardHeader title="Runs" description="The last 50." />
          <RunsTable appName={app.name} runs={runs.data} showJob={false} />
        </Card>
      )}
    </div>
  )
}
