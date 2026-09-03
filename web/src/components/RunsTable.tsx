import { Link } from 'react-router-dom'
import type { CronRun, CronRunStatus } from '../api/types'
import { duration, relativeTime } from '../lib/time'
import { Chip, type ChipTone } from '../ui/Chip/Chip'
import { Table } from '../ui/Table/Table'

export const runTone: Record<CronRunStatus, ChipTone> = { running: 'info', succeeded: 'ok', failed: 'bad', timed_out: 'warn', stopped: 'neutral' }
export const runLabel: Record<CronRunStatus, string> = { running: 'Running', succeeded: 'Succeeded', failed: 'Failed', timed_out: 'Timed out', stopped: 'Stopped' }

/**
 * Job runs, newest first. Each row links to the run's own output in the
 * Logs tab. `showJob` is for web apps with several jobs; a job app has one.
 */
export function RunsTable({ appName, runs, showJob = true }: { appName: string; runs: CronRun[]; showJob?: boolean }) {
  return (
    <Table>
      <thead>
        <tr>
          {showJob && <th>Job</th>}
          <th>Started</th>
          <th>Took</th>
          <th>Result</th>
          <th>Started by</th>
          <th aria-label="Output" />
        </tr>
      </thead>
      <tbody>
        {runs.map((r) => (
          <tr key={r.taskId}>
            {showJob && <td className="mono is-key">{r.job}</td>}
            <td className="small">{relativeTime(r.startedAt)}</td>
            <td className="small dim">{r.stoppedAt ? duration(r.startedAt, r.stoppedAt) : duration(r.startedAt)}</td>
            <td>
              <span className="row">
                <Chip tone={runTone[r.status]}>{runLabel[r.status]}</Chip>
                {r.reason && r.status !== 'succeeded' && <span className="small dim">{r.reason}</span>}
              </span>
            </td>
            <td className="small dim">{r.trigger === 'manual' ? r.triggeredBy : 'schedule'}</td>
            <td>
              <Link className="small" to={`/apps/${appName}/logs?task=${r.taskId}`}>
                Output
              </Link>
            </td>
          </tr>
        ))}
      </tbody>
    </Table>
  )
}
