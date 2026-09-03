import './Skeleton.css'

/** A grey placeholder in the shape of what is coming. */
export function Skeleton({ width = '100%', height = 14, radius = 4, className }: { width?: number | string; height?: number | string; radius?: number; className?: string }) {
  return <span className={`sk${className ? ` ${className}` : ''}`} style={{ width, height, borderRadius: radius }} aria-hidden="true" />
}

export function SkeletonText({ lines = 3, width = '100%' }: { lines?: number; width?: number | string }) {
  return (
    <span className="sk-lines" style={{ width }} aria-hidden="true">
      {Array.from({ length: lines }, (_, i) => (
        <Skeleton key={i} width={i === lines - 1 ? '62%' : '100%'} height={12} />
      ))}
    </span>
  )
}

/** Rows of a table: a wide cell, a medium one, a short one. */
export function SkeletonTable({ rows = 5, cols = 3 }: { rows?: number; cols?: number }) {
  const widths = ['42%', '26%', '14%', '10%', '8%']
  return (
    <div className="sk-table" role="status" aria-label="Loading">
      {Array.from({ length: rows }, (_, r) => (
        <div className="sk-row" key={r}>
          {Array.from({ length: cols }, (_, c) => (
            <Skeleton key={c} width={widths[c] ?? '10%'} height={12} />
          ))}
        </div>
      ))}
    </div>
  )
}

/** The apps board while it loads. */
export function SkeletonCards({ count = 3 }: { count?: number }) {
  return (
    <div className="sk-cards" role="status" aria-label="Loading">
      {Array.from({ length: count }, (_, i) => (
        <div className="sk-card" key={i}>
          <div className="row">
            <Skeleton width={30} height={30} radius={6} />
            <span className="stack stack--sm grow">
              <Skeleton width="40%" height={14} />
              <Skeleton width="65%" height={10} />
            </span>
          </div>
          <Skeleton width="80%" height={12} />
          <div className="row row--between">
            <Skeleton width={56} height={12} />
            <Skeleton width={70} height={12} />
          </div>
        </div>
      ))}
    </div>
  )
}

/** A chart card body: axis stub and a run of bars at random-ish heights. */
export function SkeletonChart({ height = 140 }: { height?: number }) {
  const hs = [40, 55, 35, 70, 60, 85, 50, 65, 45, 75, 58, 62, 38, 72, 48, 66]
  return (
    <div className="sk-chart" style={{ height }} role="status" aria-label="Loading">
      {hs.map((h, i) => (
        <Skeleton key={i} width="100%" height={`${h}%`} radius={2} />
      ))}
    </div>
  )
}

/** The app page header while the app loads. */
export function SkeletonAppHeader() {
  return (
    <div className="sk-head" role="status" aria-label="Loading">
      <div className="row">
        <Skeleton width={40} height={40} radius={6} />
        <span className="stack stack--sm">
          <Skeleton width={160} height={22} />
          <Skeleton width={240} height={11} />
        </span>
      </div>
      <Skeleton width={120} height={14} />
    </div>
  )
}
