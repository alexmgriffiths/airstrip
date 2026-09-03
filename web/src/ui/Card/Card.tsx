import type { HTMLAttributes, ReactNode } from 'react'
import './Card.css'

/**
 * A white surface on the gray field. Cards are the unit of grouping on the
 * platform; a card has an optional header row, a body, and an optional
 * footer that sits on a tinted strip (where a section's Save button lives).
 */
export function Card({
  tone = 'default',
  className,
  children,
  ...rest
}: { tone?: 'default' | 'danger' | 'flat'; children: ReactNode } & HTMLAttributes<HTMLDivElement>) {
  return (
    <div className={['card', tone !== 'default' ? `card--${tone}` : '', className ?? ''].filter(Boolean).join(' ')} {...rest}>
      {children}
    </div>
  )
}

export function CardHeader({
  title,
  description,
  actions,
}: {
  title: ReactNode
  description?: ReactNode
  actions?: ReactNode
}) {
  return (
    <div className="card__head">
      <div className="card__head-text">
        <h3 className="card__title">{title}</h3>
        {description && <p className="card__desc">{description}</p>}
      </div>
      {actions && <div className="card__actions">{actions}</div>}
    </div>
  )
}

export function CardBody({
  children,
  className,
  flush,
  ...rest
}: { children: ReactNode; className?: string; flush?: boolean } & HTMLAttributes<HTMLDivElement>) {
  return (
    <div className={['card__body', flush ? 'card__body--flush' : '', className ?? ''].filter(Boolean).join(' ')} {...rest}>
      {children}
    </div>
  )
}

export function CardFooter({
  children,
  note,
  tone = 'default',
}: {
  children?: ReactNode
  /** Left-hand explanatory text, e.g. "Applies on the next deployment." */
  note?: ReactNode
  tone?: 'default' | 'info' | 'danger'
}) {
  return (
    <div className={`card__foot${tone !== 'default' ? ` card__foot--${tone}` : ''}`}>
      <span className="card__foot-note">{note}</span>
      <div className="card__foot-actions">{children}</div>
    </div>
  )
}
