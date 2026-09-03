import { useEffect, type ReactNode } from 'react'
import { Button } from '../Button/Button'
import './Drawer.css'

/**
 * A panel that slides up from the bottom of the viewport and sits over the
 * page, aligned with the content column. Escape closes it. The page it
 * covers keeps scrolling underneath; leave room with `Drawer.Spacer`.
 */
export function Drawer({
  open,
  title,
  onClose,
  actions,
  children,
  height = '46vh',
}: {
  open: boolean
  title: ReactNode
  onClose: () => void
  actions?: ReactNode
  children: ReactNode
  height?: number | string
}) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])

  if (!open) return null
  return (
    <div className="drawer" role="dialog" aria-label={typeof title === 'string' ? title : undefined} style={{ height }}>
      <div className="drawer__inner">
        <div className="drawer__head">
          <div className="drawer__title">{title}</div>
          <div className="drawer__actions">
            {actions}
            <Button variant="ghost" size="sm" onClick={onClose} aria-label="Close">
              Close
            </Button>
          </div>
        </div>
        <div className="drawer__body">{children}</div>
      </div>
    </div>
  )
}

/** Reserve space at the bottom of the page so content is not hidden under an open drawer. */
export function DrawerSpacer({ open, height = '46vh' }: { open: boolean; height?: number | string }) {
  return open ? <div style={{ height }} aria-hidden="true" /> : null
}
