import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import './Settings.css'

/**
 * The line under a control that has hit its tier's ceiling: what Reliable
 * would allow instead, with "Reliable" linking to the tier control that
 * changes it. `to` is a hash on the same page by default, a route elsewhere.
 */
export function CeilingNote({ to = '#tier', children }: { to?: string; children: ReactNode }) {
  const word = 'Reliable'
  return (
    <p className="ceiling">
      {to.startsWith('#') ? (
        <a className="ceiling__link" href={to}>
          {word}
        </a>
      ) : (
        <Link className="ceiling__link" to={to}>
          {word}
        </Link>
      )}{' '}
      raises this to {children}.
    </p>
  )
}
