import type { ReactNode } from 'react'
import { Button } from '../Button/Button'
import './Feedback.css'

export type NoticeTone = 'neutral' | 'info' | 'warn' | 'error' | 'accent'

/** An inline message with a tinted ground. Errors get role=alert. */
export function Notice({ tone = 'neutral', children, actions }: { tone?: NoticeTone; children: ReactNode; actions?: ReactNode }) {
  return (
    <div className={`notice notice--${tone}`} role={tone === 'error' ? 'alert' : 'status'}>
      <div className="notice__text">{children}</div>
      {actions && <div className="notice__actions">{actions}</div>}
    </div>
  )
}

export function ErrorNote({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  return (
    <Notice tone="error" actions={actions}>
      {children}
    </Notice>
  )
}

/** Muted text with animated ellipsis, for anything still on its way. */
export function Loading({ children = 'Loading' }: { children?: ReactNode }) {
  return (
    <div className="loading" role="status">
      {children}
    </div>
  )
}

/** A centered invitation to act, for lists with nothing in them yet. */
export function EmptyState({
  title,
  body,
  action,
  compact,
}: {
  title: string
  body?: ReactNode
  action?: { to: string; label: string } | ReactNode
  compact?: boolean
}) {
  const isLink = (a: unknown): a is { to: string; label: string } =>
    !!a && typeof a === 'object' && 'to' in (a as object) && 'label' in (a as object)
  return (
    <div className={`empty${compact ? ' empty--compact' : ''}`}>
      <h2 className="empty__title">{title}</h2>
      {body && <p className="empty__body">{body}</p>}
      {action &&
        (isLink(action) ? (
          <Button to={action.to} variant="primary">
            {action.label}
          </Button>
        ) : (
          <div>{action}</div>
        ))}
    </div>
  )
}
