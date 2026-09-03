import { useEffect, useState } from 'react'
import './SideIndex.css'

export type IndexItem = { id: string; label: string; tone?: 'danger' }

/**
 * A sticky list of in-page anchors for a long settings page. Highlights the
 * section nearest the top of the viewport.
 */
export function SideIndex({ items, ariaLabel = 'On this page' }: { items: IndexItem[]; ariaLabel?: string }) {
  const [active, setActive] = useState(items[0]?.id)

  useEffect(() => {
    const els = items.map((i) => document.getElementById(i.id)).filter((e): e is HTMLElement => !!e)
    if (els.length === 0) return
    const update = () => {
      const line = 120
      let best = els[0]
      for (const el of els) {
        if (el.getBoundingClientRect().top - line <= 0) best = el
      }
      setActive(best.id)
    }
    update()
    window.addEventListener('scroll', update, { passive: true })
    window.addEventListener('resize', update)
    return () => {
      window.removeEventListener('scroll', update)
      window.removeEventListener('resize', update)
    }
  }, [items])

  return (
    <nav className="sideindex" aria-label={ariaLabel}>
      {items.map((i) => (
        <a
          key={i.id}
          href={`#${i.id}`}
          className={`sideindex__item${active === i.id ? ' is-active' : ''}${i.tone === 'danger' ? ' is-danger' : ''}`}
          aria-current={active === i.id ? 'location' : undefined}
        >
          {i.label}
        </a>
      ))}
    </nav>
  )
}
