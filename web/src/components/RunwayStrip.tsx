import type { DeploymentStatus } from '../api/types'

const LIGHTS = 16
const stages = ['Queued', 'Build', 'Deploy', 'Live'] as const

/** How far down the runway each status has taxied, in lights (0..16). */
function progress(status: DeploymentStatus | null): { lit: number; stage: number; pulse: boolean } {
  switch (status) {
    case 'queued':
      return { lit: 2, stage: 0, pulse: true }
    case 'building':
      return { lit: 7, stage: 1, pulse: true }
    case 'deploying':
      return { lit: 12, stage: 2, pulse: true }
    case 'live':
      return { lit: LIGHTS, stage: 3, pulse: false }
    case 'failed':
      return { lit: 7, stage: 1, pulse: false }
    case 'superseded':
      return { lit: LIGHTS, stage: 3, pulse: false }
    default:
      return { lit: 0, stage: -1, pulse: false }
  }
}

/**
 * The deployment progress bar, drawn as a runway: threshold stripes, a dashed
 * centerline, and edge lights that come on as the deployment taxis toward
 * "live". Green when it lands, red where it stopped if it failed.
 */
export function RunwayStrip({
  status,
  failedAt,
  legend = true,
}: {
  status: DeploymentStatus | null
  /** For failed deployments: which phase failed, to place the red lights. */
  failedAt?: 'build' | 'deploy'
  legend?: boolean
}) {
  const p = progress(status)
  if (status === 'failed' && failedAt === 'deploy') {
    p.lit = 12
    p.stage = 2
  }
  const cls = ['runway', status ? `runway--${status}` : ''].join(' ')
  return (
    <div>
      <div className={cls} role="img" aria-label={status ? `Deployment ${status}` : 'Not deployed'}>
        <div className="runway__lights" aria-hidden="true">
          {Array.from({ length: LIGHTS }, (_, i) => {
            const on = i < p.lit
            const last = on && i === p.lit - 1 && p.pulse
            return <span key={i} className={`runway__light${on ? ' runway__light--on' : ''}${last ? ' runway__light--pulse' : ''}`} />
          })}
        </div>
      </div>
      {legend && (
        <div className="runway__legend" aria-hidden="true">
          {stages.map((s, i) => (
            <span key={s} className={i === p.stage ? 'is-current' : ''}>
              {s}
            </span>
          ))}
        </div>
      )}
    </div>
  )
}
