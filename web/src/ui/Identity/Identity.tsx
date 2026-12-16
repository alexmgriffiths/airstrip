import { useState } from 'react'
import { useProduct } from '../../lib/product'
import './Identity.css'

/**
 * The product mark: the first letter of the product name on an accent tile,
 * sized in pixels. Used in the corner and nowhere else. `public/favicon.svg`
 * is the same tile drawn by hand, since a favicon cannot load the font.
 */
export function Mark({ size = 20 }: { size?: number }) {
  const { name } = useProduct()
  const letter = name.trim().charAt(0).toUpperCase() || '?'
  return (
    <svg className="mark" width={size} height={size} viewBox="0 0 32 32" aria-hidden="true" focusable="false">
      <rect width="32" height="32" rx="7" fill="var(--accent, #2f4de0)" />
      {/* Baseline at 24 with a 22px face puts the cap height between 8 and 24, like the favicon. */}
      <text x="16" y="24" textAnchor="middle" fontFamily="var(--font)" fontWeight="700" fontSize="22" fill="#fff">
        {letter}
      </text>
    </svg>
  )
}

/** Mark plus the product name. Links home when `href` is given. */
export function Wordmark({ size = 'md' }: { size?: 'md' | 'lg' }) {
  const { name } = useProduct()
  return (
    <span className={`wordmark wordmark--${size}`}>
      <Mark size={size === 'lg' ? 28 : 20} />
      <span className="wordmark__name">{name}</span>
    </span>
  )
}

/** Initial in a circle, for the signed-in person. */
export function Avatar({ name, size = 26 }: { name: string; size?: number }) {
  const initial = name.trim().charAt(0).toUpperCase() || '?'
  return (
    <span className="avatar" style={{ width: size, height: size, fontSize: Math.round(size * 0.42) }} aria-hidden="true">
      {initial}
    </span>
  )
}

/** A two-letter glyph for a framework, so app cards scan by shape as well as name. */
/**
 * The square next to an app's name. The repo's own favicon when the last
 * build found one; otherwise a letter for the framework; and when the
 * framework is unknown, the app's initials rather than "UN".
 */
export function FrameworkGlyph({ framework, iconUrl, label }: { framework: string; iconUrl?: string; label?: string }) {
  const [broken, setBroken] = useState(false)
  const known = glyphs[framework]
  const initials = (label ?? '')
    .split(/[-_\s]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]!.toUpperCase())
    .join('')
  const g = known ?? (framework && framework !== 'unknown' ? { short: framework.slice(0, 2).toUpperCase(), name: framework } : { short: initials || '?', name: label || 'unknown framework' })
  if (iconUrl && !broken) {
    return (
      <span className="fwglyph fwglyph--icon" title={label ?? g.name} aria-label={label ?? g.name}>
        <img src={iconUrl} alt="" onError={() => setBroken(true)} />
      </span>
    )
  }
  return (
    <span className="fwglyph" title={g.name} aria-label={g.name}>
      {g.short}
    </span>
  )
}

const glyphs: Record<string, { short: string; name: string }> = {
  next: { short: 'N', name: 'Next.js' },
  vite: { short: 'V', name: 'Vite' },
  react: { short: 'R', name: 'React' },
  node: { short: 'JS', name: 'Node' },
  python: { short: 'Py', name: 'Python' },
  go: { short: 'Go', name: 'Go' },
  static: { short: 'S', name: 'Static site' },
  dockerfile: { short: 'D', name: 'Dockerfile' },
  astro: { short: 'A', name: 'Astro' },
  remix: { short: 'Rx', name: 'Remix' },
  nuxt: { short: 'Nx', name: 'Nuxt' },
  svelte: { short: 'Sv', name: 'Svelte' },
}
