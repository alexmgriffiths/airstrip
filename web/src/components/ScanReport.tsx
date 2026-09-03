import { useState } from 'react'
import type { Deployment, ScanFinding } from '../api/types'
import { Button } from '../ui/Button/Button'
import { Chip } from '../ui/Chip/Chip'
import { Notice } from '../ui/Feedback/Feedback'
import { Input } from '../ui/Form/Input'
import './ScanReport.css'

/**
 * What the security scan found, in plain words: a headline, then one row per
 * finding with what to update and how. Admins get an "Allow" per
 * vulnerability (never per secret) that lets the next build through; members
 * are told who can do that. Pure: the page decides whether allowing is
 * possible and what happens after.
 */
export function ScanReport({
  deployment,
  onAllow,
  onRetry,
}: {
  deployment: Deployment
  /** Present for admins only: allow this id everywhere, then the caller usually offers a rebuild. */
  onAllow?: (finding: ScanFinding, note: string) => Promise<void>
  /** Rebuild the same commit now, once every blocking finding is fixed or allowed. */
  onRetry?: () => void
}) {
  const findings = deployment.scanFindings ?? []
  if (findings.length === 0 && !deployment.scanSummary) return null
  const blocked = deployment.scanPassed === false && deployment.buildStatus === 'failed'
  const blocking = findings.filter((f) => !f.allowed)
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
        <b>{blocked ? 'Blocked by the security scan.' : 'Security scan passed with allowed findings.'}</b> {deployment.scanSummary}
        {blocked && !onAllow && blocking.some((f) => f.kind === 'vuln') && (
          <>
            {' '}
            If a finding does not apply to this app, an admin can allow it under Admin → Allowed vulnerabilities; mention the id shown below.
          </>
        )}
      </Notice>
      <ul className="scan__list">
        {findings.map((f) => (
          <FindingRow key={`${f.kind}:${f.id}:${f.package}:${f.path}`} finding={f} onAllow={onAllow} />
        ))}
      </ul>
      {blocked && onRetry && (
        <div className="row">
          <Button size="sm" variant="secondary" onClick={onRetry}>
            Build again
          </Button>
          <span className="small dim">Once the fixes are pushed, or the findings allowed, the same commit can be rebuilt.</span>
        </div>
      )}
    </div>
  )
}

function FindingRow({ finding: f, onAllow }: { finding: ScanFinding; onAllow?: (finding: ScanFinding, note: string) => Promise<void> }) {
  const [asking, setAsking] = useState(false)
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const canAllow = !!onAllow && f.kind === 'vuln' && !f.allowed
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
    <li className={`scan__item${f.allowed ? ' is-allowed' : ''}`}>
      <div className="scan__head row row--wrap">
        <Chip tone={f.allowed ? 'neutral' : f.severity === 'CRITICAL' ? 'bad' : 'warn'}>{f.allowed ? 'allowed' : f.severity.toLowerCase()}</Chip>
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
      {canAllow && !asking && (
        <div>
          <Button size="sm" variant="ghost" onClick={() => setAsking(true)}>
            Allow {f.id} on every app
          </Button>
        </div>
      )}
      {canAllow && asking && (
        <form
          className="row row--wrap scan__allow"
          onSubmit={(e) => {
            e.preventDefault()
            setBusy(true)
            void onAllow!(f, note.trim()).finally(() => {
              setBusy(false)
              setAsking(false)
            })
          }}
        >
          <Input value={note} onChange={(e) => setNote(e.target.value)} placeholder="Why it does not apply (kept in the audit log)" required style={{ width: 320 }} autoFocus />
          <Button type="submit" size="sm" variant="primary" loading={busy} disabled={!note.trim()}>
            Allow
          </Button>
          <Button type="button" size="sm" variant="ghost" onClick={() => setAsking(false)} disabled={busy}>
            Cancel
          </Button>
        </form>
      )}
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
