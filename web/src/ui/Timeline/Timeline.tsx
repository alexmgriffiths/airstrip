import type { ReactNode } from 'react'
import type { StatusTone } from '../Status/Status'
import './Timeline.css'

/** A vertical rail. Children are TimelineNodes. */
export function Timeline({ children, ariaLabel }: { children: ReactNode; ariaLabel?: string }) {
  return (
    <ol className="tl" aria-label={ariaLabel}>
      {children}
    </ol>
  )
}

/**
 * One node on the rail: a coloured dot, a mono number, a title line, a meta
 * line, optional trailing content on the right, and an expandable body.
 * Clicking the head toggles the body when `onToggle` is given.
 */
export function TimelineNode({
  tone = 'neutral',
  pulse,
  number,
  title,
  meta,
  aside,
  open,
  onToggle,
  children,
}: {
  tone?: StatusTone
  pulse?: boolean
  number?: ReactNode
  title: ReactNode
  meta?: ReactNode
  aside?: ReactNode
  open?: boolean
  onToggle?: () => void
  children?: ReactNode
}) {
  const head = (
    <>
      {number !== undefined && <span className="tl__num">{number}</span>}
      <span className="tl__text">
        <span className="tl__title">{title}</span>
        {meta && <span className="tl__meta">{meta}</span>}
      </span>
      {aside && <span className="tl__aside">{aside}</span>}
    </>
  )
  return (
    <li className={`tl__node tl__node--${tone}${pulse ? ' is-pulse' : ''}${open ? ' is-open' : ''}`}>
      <span className="tl__dot" aria-hidden="true" />
      {onToggle ? (
        <button type="button" className="tl__head tl__head--button" onClick={onToggle} aria-expanded={!!open}>
          {head}
        </button>
      ) : (
        <div className="tl__head">{head}</div>
      )}
      {open && children && <div className="tl__body">{children}</div>}
    </li>
  )
}
