import { useEffect, useRef } from 'react'
import type { LogLine } from '../api/types'
import { clock } from '../lib/time'

export function LogBox({
  lines,
  empty = 'Nothing logged yet.',
  follow = true,
}: {
  lines: LogLine[]
  empty?: string
  follow?: boolean
}) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!follow || !ref.current) return
    ref.current.scrollTop = ref.current.scrollHeight
  }, [lines, follow])

  return (
    <div className="logbox" ref={ref}>
      {lines.length === 0 ? (
        <div className="logbox__empty">{empty}</div>
      ) : (
        lines.map((l, i) => (
          <div className="logbox__line" key={`${l.ts}-${i}`}>
            <span className="logbox__ts">{clock(l.ts)}</span>
            <span>{l.message}</span>
          </div>
        ))
      )}
    </div>
  )
}
