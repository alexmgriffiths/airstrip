import type { Deployment, ScanFinding } from '../api/types'
import { ConfirmButton } from '../ui/Actions/ConfirmButton'
import { Button } from '../ui/Button/Button'
import { Chip } from '../ui/Chip/Chip'
import { Notice } from '../ui/Feedback/Feedback'
import './ScanReport.css'

/**
 * What the security scan found, in plain words: a headline, then one row per
 * finding with what to update and how. A workspace owner or admin can deploy
 * one blocked deployment anyway. Pure: the page decides what is possible and
 * what happens after.
 */
export function ScanReport({
  deployment,
  onRetry,
  onOverride,
}: {
  deployment: Deployment
  /** Rebuild the same commit now, once every blocking finding is fixed. */
  onRetry?: () => void
  /** Present for workspace owners and admins on a blocked deployment: deploy it anyway. */
  onOverride?: () => Promise<void>
}) {
  const findings = deployment.scanFindings ?? []
  if (findings.length === 0 && !deployment.scanSummary) return null
  const blocked = deployment.scanBlocked !== '' || (deployment.scanPassed === false && deployment.buildStatus === 'failed')
  const overrideQuestion =
    deployment.scanBlocked === 'secrets' ? 'Deploy with the secret finding?' : 'Deploy with these vulnerabilities?'
  // Failed in the scan-or-push step with nothing read back: say where to look, no more.
  if (blocked && findings.length === 0) {
    return (
      <Notice tone="error">
        <b>Build failed at the scan or push step.</b> {deployment.scanSummary}
      </Notice>
    )
  }
  return (
    <div className="scan stack">
      <Notice tone={blocked ? 'error' : 'warn'}>
        <b>{blocked ? 'Blocked by the security scan.' : 'The security scan reported findings.'}</b> {deployment.scanSummary}
      </Notice>
      <ul className="scan__list">
        {findings.map((f) => (
          <FindingRow key={`${f.kind}:${f.id}:${f.package}:${f.path}`} finding={f} />
        ))}
      </ul>
      {!blocked && findings.length > 0 && <p className="small dim">These were reported; the deployment went live.</p>}
      {blocked && (onRetry || onOverride) && (
        <div className="row row--wrap">
          {onRetry && (
            <Button size="sm" variant="secondary" onClick={onRetry}>
              Build again
            </Button>
          )}
          {onOverride && <ConfirmButton label="Deploy anyway" question={overrideQuestion} onConfirm={onOverride} />}
          <span className="small dim">
            Once the fixes are pushed, the same commit can be rebuilt.
            {onOverride && ' Deploying anyway puts this build live with the findings above.'}
          </span>
        </div>
      )}
    </div>
  )
}

function FindingRow({ finding: f }: { finding: ScanFinding }) {
  const what =
    f.kind === 'secret' ? (
      <>
        <b>{f.title || 'A secret'}</b> in <span className="mono">{f.path}</span>
        {f.line > 0 && <span className="dim"> line {f.line}</span>}
      </>
    ) : (
      <>
        <b className="mono">{f.package}</b> <span className="mono dim">{f.installed}</span>
        {f.fixed && (
          <>
            <span className="dim"> → fixed in </span>
            <span className="mono">{f.fixed}</span>
          </>
        )}
      </>
    )
  return (
    <li className="scan__item">
      <div className="scan__head row row--wrap">
        <Chip tone={f.severity === 'CRITICAL' ? 'bad' : 'warn'}>{f.severity.toLowerCase()}</Chip>
        <span className="scan__what">{what}</span>
        <span className="scan__id small">
          {f.url ? (
            <a href={f.url} target="_blank" rel="noreferrer" className="mono">
              {f.id}
            </a>
          ) : (
            <span className="mono">{f.id}</span>
          )}
        </span>
      </div>
      {f.title && f.kind === 'vuln' && <div className="small muted">{f.title}</div>}
      <p className="scan__advice small">
        <Advice text={f.advice} />
      </p>
    </li>
  )
}

/** Renders the advice text with `code` spans in monospace. */
function Advice({ text }: { text: string }) {
  const parts = text.split(/(`[^`]+`)/g)
  return (
    <>
      {parts.map((p, i) =>
        p.startsWith('`') && p.endsWith('`') ? (
          <code key={i} className="mono">
            {p.slice(1, -1)}
          </code>
        ) : (
          <span key={i}>{p}</span>
        ),
      )}
    </>
  )
}
