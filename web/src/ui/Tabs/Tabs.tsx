import { NavLink } from 'react-router-dom'
import './Tabs.css'

export type TabItem = { to: string; label: string; end?: boolean }

/**
 * Route-driven tabs. Each item is a NavLink so the active tab follows the URL
 * and the back button works. `bleed` lets the strip run edge to edge under a
 * top bar.
 */
export function Tabs({ items, ariaLabel, bleed }: { items: TabItem[]; ariaLabel: string; bleed?: boolean }) {
  return (
    <nav className={`tabs${bleed ? ' tabs--bleed' : ''}`} aria-label={ariaLabel}>
      <div className="tabs__inner">
        {items.map((t) => (
          <NavLink key={t.to} to={t.to} end={t.end} className={({ isActive }) => `tabs__tab${isActive ? ' is-active' : ''}`}>
            {t.label}
          </NavLink>
        ))}
      </div>
    </nav>
  )
}
