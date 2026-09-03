import { useEffect, useRef, type ReactNode } from 'react'
import './Popover.css'

/**
 * A small panel anchored under its trigger. Closes on Escape and on a click
 * outside. The trigger is rendered by the caller so it keeps its own look.
 */
export function Popover({ open, onClose, trigger, children, align = 'start' }: { open: boolean; onClose: () => void; trigger: ReactNode; children: ReactNode; align?: 'start' | 'end' }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) onClose()
    }
    document.addEventListener('keydown', onKey)
    document.addEventListener('mousedown', onDown)
    return () => {
      document.removeEventListener('keydown', onKey)
      document.removeEventListener('mousedown', onDown)
    }
  }, [open, onClose])
  return (
    <div className="popover" ref={ref}>
      {trigger}
      {open && (
        <div className={`popover__panel popover__panel--${align}`} role="dialog">
          {children}
        </div>
      )}
    </div>
  )
}
