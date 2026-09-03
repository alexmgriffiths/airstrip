import { useEffect, useRef, useState } from 'react'
import './SideIndex.css'

export type IndexItem = { id: string; label: string; tone?: 'danger' }

/**
 * A sticky list of in-page anchors for a long settings page. Highlights the
 * section nearest the top of the viewport; when the page is scrolled to the
 * bottom, the last section; and after a click, the section that was clicked
 * (the page often cannot scroll far enough to bring the last sections up to
 * the top, so scroll position alone would keep an earlier one highlighted).
 */
export function SideIndex({ items, ariaLabel = 'On this page' }: { items: IndexItem[]; ariaLabel?: string }) {
  const [active, setActive] = useState(items[0]?.id)
  // Set by a click; cleared once the scroll it caused has settled, so the
  // next scroll the user makes takes over again.
  const pinned = useRef<string | null>(null)
  const settle = useRef<number | undefined>(undefined)

  useEffect(() => {
    const els = items.map((i) => document.getElementById(i.id)).filter((e): e is HTMLElement => !!e)
    if (els.length === 0) return
    const update = () => {
      if (pinned.current) {
        window.clearTimeout(settle.current)
        settle.current = window.setTimeout(() => {
          pinned.current = null
        }, 200)
        return
      }
      const doc = document.documentElement
      const atBottom = window.innerHeight + window.scrollY >= doc.scrollHeight - 2
      if (atBottom) {
        setActive(els[els.length - 1].id)
        return
      }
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
      window.clearTimeout(settle.current)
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
          onClick={() => {
            pinned.current = i.id
            setActive(i.id)
            // If the click causes no scroll at all, nothing will unpin; do it here.
            window.clearTimeout(settle.current)
            settle.current = window.setTimeout(() => {
              pinned.current = null
            }, 600)
          }}
        >
          {i.label}
        </a>
      ))}
    </nav>
  )
}
