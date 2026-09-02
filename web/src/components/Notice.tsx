import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'

export function ErrorNote({ children }: { children: ReactNode }) {
  return (
    <div className="notice notice--error" role="alert">
      {children}
    </div>
  )
}

export function Loading({ children = 'Loading' }: { children?: ReactNode }) {
  return <div className="loading">{children}</div>
}

export function Empty({
  title,
  body,
  action,
}: {
  title: string
  body?: ReactNode
  action?: { to: string; label: string }
}) {
  return (
    <div className="card empty">
      <h2>{title}</h2>
      {body && <p>{body}</p>}
      {action && (
        <Link to={action.to} className="btn btn--primary">
          {action.label}
        </Link>
      )}
    </div>
  )
}
