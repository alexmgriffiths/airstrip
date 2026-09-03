import type { ReactNode } from 'react'
import './Chip.css'

export type ChipTone = 'neutral' | 'ok' | 'warn' | 'bad' | 'info' | 'accent'

/** A small labelled pill: attached add-ons, branches, roles, stages. */
export function Chip({
  tone = 'neutral',
  mono,
  children,
  title,
}: {
  tone?: ChipTone
  mono?: boolean
  children: ReactNode
  title?: string
}) {
  return (
    <span className={`chip chip--${tone}${mono ? ' chip--mono' : ''}`} title={title}>
      {children}
    </span>
  )
}
