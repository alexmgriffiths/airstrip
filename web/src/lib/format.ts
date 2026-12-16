/** "48.2 KB", "1.9 MB". Binary-ish but rounded the way people expect. */
export function bytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return ''
  if (n < 1024) return `${n} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let v = n / 1024
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${units[i]}`
}

/** "18,920". Planner estimates below zero read as "unknown". */
export function count(n: number): string {
  if (n < 0) return 'unknown'
  return n.toLocaleString('en')
}

/** Last path segment of an object key, or the folder name for a prefix. */
export function baseName(key: string): string {
  const k = key.endsWith('/') ? key.slice(0, -1) : key
  return k.slice(k.lastIndexOf('/') + 1)
}

/** Percentages: one decimal while small, whole numbers once they matter. "0.1%" not "0%". */
export function pct(v: number): string {
  if (!Number.isFinite(v)) return ''
  return v < 10 ? v.toFixed(1) : String(Math.round(v))
}

/** Postgres settings as people read them: "30s" → "30 s", "8MB" → "8 MB", "1min" → "1 min". */
export function setting(s: string): string {
  return s.trim().replace(/^(\d+(?:\.\d+)?)\s*([a-zA-Z]+)$/, '$1 $2')
}
