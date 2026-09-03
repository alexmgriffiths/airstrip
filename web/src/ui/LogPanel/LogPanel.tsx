import { useEffect, useRef } from 'react'
import type { LogLine } from '../../api/types'
import { clock } from '../../lib/time'
import './LogPanel.css'

const ERROR_RE = /\b(error|err|fatal|panic|exception|failed|500)\b/i

/**
 * The always-dark terminal panel. Same component for build logs and runtime
 * logs: timestamps in the gutter, wrapped lines, error-looking lines tinted,
 * and the view pinned to the bottom while `follow` is on.
 */
export function LogPanel({
  lines,
  empty = 'Nothing logged yet.',
  follow = true,
  maxHeight = 520,
  live,
}: {
  lines: LogLine[]
  empty?: string
  follow?: boolean
  maxHeight?: number | string
  /** Shows a blinking cursor at the end, for a log that is still being written. */
  live?: boolean
}) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!follow || !ref.current) return
    ref.current.scrollTop = ref.current.scrollHeight
  }, [lines, follow])

  return (
    <div className="logpanel" ref={ref} style={{ maxHeight }} role="log" aria-live={live ? 'polite' : 'off'}>
      {lines.length === 0 ? (
        <div className="logpanel__empty">{empty}</div>
      ) : (
        lines.map((l, i) => (
          <div className={`logpanel__line${ERROR_RE.test(l.message) ? ' is-error' : ''}`} key={`${l.ts}-${i}`}>
            <span className="logpanel__ts">{clock(l.ts)}</span>
            <span className="logpanel__msg">{l.message}</span>
          </div>
        ))
      )}
      {live && lines.length > 0 && <div className="logpanel__cursor" aria-hidden="true" />}
    </div>
  )
}
