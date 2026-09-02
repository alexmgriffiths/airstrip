import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError } from '../../api/client'
import type { LogLine } from '../../api/types'
import { LogBox } from '../../components/LogBox'
import { ErrorNote } from '../../components/Notice'
import { useApp } from '../AppDetail'

const MAX_LINES = 2000

export function Logs() {
  const { app } = useApp()
  const [lines, setLines] = useState<LogLine[]>([])
  const [error, setError] = useState<string | null>(null)
  const [follow, setFollow] = useState(true)
  const [loaded, setLoaded] = useState(false)
  const since = useRef<string | null>(null)

  const fetchMore = useCallback(async () => {
    try {
      const res = await api.logs(app.name, since.current, 200)
      if (res.nextSince) since.current = res.nextSince
      if (res.lines.length) {
        setLines((prev) => {
          const next = [...prev, ...res.lines]
          return next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next
        })
      }
      setError(null)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Could not fetch logs.')
    } finally {
      setLoaded(true)
    }
  }, [app.name])

  // Initial load, and reset when switching apps.
  useEffect(() => {
    since.current = null
    setLines([])
    setLoaded(false)
    void fetchMore()
  }, [fetchMore])

  useEffect(() => {
    if (!follow) return
    const id = window.setInterval(() => void fetchMore(), 4_000)
    return () => window.clearInterval(id)
  }, [follow, fetchMore])

  return (
    <div className="stack">
      <div className="row row--between row--wrap">
        <p className="muted small">Output from the running app, newest at the bottom.</p>
        <div className="row">
          <label className="switch">
            <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} />
            <span className="switch__track" aria-hidden="true" />
            <span className="small">Auto-refresh</span>
          </label>
          <button className="btn btn--sm" onClick={() => void fetchMore()}>
            Refresh
          </button>
          <button
            className="btn btn--sm btn--ghost"
            onClick={() => {
              setLines([])
            }}
          >
            Clear
          </button>
        </div>
      </div>
      {error && <ErrorNote>{error}</ErrorNote>}
      <LogBox
        lines={lines}
        follow={follow}
        empty={loaded ? 'Nothing logged yet. Logs appear here once the app starts and writes to stdout.' : 'Loading…'}
      />
    </div>
  )
}
