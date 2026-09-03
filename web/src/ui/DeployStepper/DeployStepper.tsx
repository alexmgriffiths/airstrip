import type { Deployment } from '../../api/types'
import './DeployStepper.css'

export type StepState = 'pending' | 'done' | 'now' | 'bad' | 'muted' | 'skipped'

export type Step = { label: string; state: StepState; detail?: string }

/**
 * Turns a deployment into the five things that happen to it, in order:
 * queued, build, security scan, rollout, live. The scan is part of the build
 * job on the server, so it is inferred from `scanPassed` and `buildStatus`.
 */
export function stepsFor(d: Deployment | null | undefined): Step[] {
  const base: Step[] = [
    { label: 'Queued', state: 'pending' },
    { label: 'Build', state: 'pending' },
    { label: 'Scan', state: 'pending' },
    { label: 'Rollout', state: 'pending' },
    { label: 'Live', state: 'pending' },
  ]
  if (!d) return base
  const set = (i: number, s: StepState, detail?: string) => {
    base[i] = { ...base[i], state: s, detail }
  }
  // Image reuse (rollback, settings redeploy, flush): no build, no scan.
  const skip = d.buildStatus === 'skipped'
  const markSkipped = () => {
    if (!skip) return
    set(1, 'skipped', 'Build skipped')
    set(2, 'skipped', 'Scan skipped')
  }
  switch (d.status) {
    case 'queued':
      set(0, 'now')
      break
    case 'building':
      set(0, 'done')
      set(1, 'now')
      break
    case 'deploying':
      set(0, 'done')
      set(1, 'done')
      set(2, 'done')
      set(3, 'now')
      markSkipped()
      break
    case 'live':
      base.forEach((_, i) => set(i, 'done'))
      markSkipped()
      break
    case 'superseded':
      base.forEach((_, i) => set(i, 'muted'))
      markSkipped()
      break
    case 'failed':
      set(0, 'done')
      if (d.buildStatus === 'failed') {
        if (d.scanPassed === false) {
          set(1, 'done')
          set(2, 'bad', 'Scan failed')
        } else {
          set(1, 'bad', 'Build failed')
        }
      } else {
        set(1, 'done')
        set(2, 'done')
        set(3, 'bad', 'Rollout failed')
        markSkipped()
      }
      break
  }
  return base
}

/**
 * The labelled stepper from the design wizard: every phase named, ticks as
 * they complete, the failing one marked in red. Non-engineers learn what a
 * deployment is by watching one.
 */
export function DeployStepper({ deployment, compact }: { deployment: Deployment | null | undefined; compact?: boolean }) {
  const steps = stepsFor(deployment)
  const label = deployment ? `Deployment ${deployment.status}` : 'Not deployed'
  return (
    <ol className={`stepper${compact ? ' stepper--compact' : ''}`} aria-label={label}>
      {steps.map((s, i) => (
        <li key={s.label} className={`stepper__step is-${s.state}`}>
          <span className="stepper__node" aria-hidden="true">
            {s.state === 'done' || s.state === 'muted' ? '✓' : s.state === 'bad' ? '!' : s.state === 'skipped' ? '–' : i + 1}
          </span>
          <span className="stepper__label">{s.detail ?? s.label}</span>
          {i < steps.length - 1 && <span className={`stepper__line${s.state === 'done' || s.state === 'muted' || s.state === 'skipped' ? ' is-done' : ''}`} aria-hidden="true" />}
        </li>
      ))}
    </ol>
  )
}
