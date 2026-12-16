import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, ApiError } from '../../api/client'
import type { LogLine } from '../../api/types'
import { Button } from '../../ui/Button/Button'
import { ErrorNote, Notice } from '../../ui/Feedback/Feedback'
import { Switch } from '../../ui/Form/Switch'
import { LogPanel } from '../../ui/LogPanel/LogPanel'
import { useApp } from '../AppDetail'

const MAX_LINES = 2000

export function Logs() {
  const { app } = useApp()
  const [params] = useSearchParams()
  // ?task=<id> shows one task's output (a scheduled job run) instead of the live stream.
  const task = params.get('task')
  const [lines, setLines] = useState<LogLine[]>([])
  const [error, setError] = useState<string | null>(null)
  const [follow, setFollow] = useState(true)
  const [loaded, setLoaded] = useState(false)
  const since = useRef<string | null>(null)

  const fetchMore = useCallback(async () => {
    try {
      if (task) {
        const res = await api.logs(app.name, null, 1000, task)
        setLines(res.lines)
        setError(null)
        return
      }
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
  }, [app.name, task])

  // Initial load, and reset when switching apps.
  useEffect(() => {
    since.current = null
    setLines([])
    setLoaded(false)
    void fetchMore()
  }, [fetchMore])

  useEffect(() => {
    if (!follow || task || app.runtime === 'static') return
    const id = window.setInterval(() => void fetchMore(), 4_000)
    return () => window.clearInterval(id)
  }, [follow, fetchMore, task, app.runtime])

  if (app.runtime === 'static') {
    return (
      <div className="stack">
        <Notice tone="info">This app is static files on a CDN. It runs no server, so it has no server logs; below is the edge's record of requests, refreshed on demand.</Notice>
        <div className="row row--between row--wrap">
          <p className="muted small">Requests to the site, oldest first, as the edge logged them.</p>
          <Button size="sm" onClick={() => void fetchMore()}>
            Refresh
          </Button>
        </div>
        {error && <ErrorNote>{error}</ErrorNote>}
        <LogPanel lines={lines} follow={false} live={false} maxHeight="min(70vh, 720px)" empty={loaded ? 'No requests logged yet. The edge writes its log a few minutes after a visit.' : 'Loading…'} />
      </div>
    )
  }
  return (
    <div className="stack">
      {task && (
        <Notice tone="info">
          Output of one job run (task <span className="mono">{task.slice(0, 8)}</span>). <Link to={`/apps/${app.name}/logs`}>Back to the live logs</Link>.
        </Notice>
      )}
      <div className="row row--between row--wrap">
        <p className="muted small">{task ? 'Everything this run wrote, oldest first.' : 'Output from the running app, newest at the bottom.'}</p>
        <div className="row">
          {!task && <Switch checked={follow} onChange={setFollow} label={<span className="small">Follow</span>} />}
          <Button size="sm" onClick={() => void fetchMore()}>
            Refresh
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setLines([])}>
            Clear
          </Button>
        </div>
      </div>
      {error && <ErrorNote>{error}</ErrorNote>}
      <LogPanel
        lines={lines}
        follow={follow && !task}
        live={follow && !task}
        maxHeight="min(70vh, 720px)"
        empty={loaded ? 'Nothing logged yet. Logs appear here once the app starts and writes to stdout.' : 'Loading…'}
      />
    </div>
  )
}
