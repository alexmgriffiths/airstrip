import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError } from '../api/client'
import { useProduct } from './product'

type State<T> = { data: T | null; error: string | null; loading: boolean; refreshing: boolean }

/**
 * Fetches once, then re-fetches every `intervalMs` while `active` is true.
 * `deps` restarts the cycle. Returns the latest data plus a manual reload.
 */
export function usePoll<T>(
  fetcher: () => Promise<T>,
  opts: { intervalMs?: number; active?: boolean; deps?: unknown[] } = {},
): State<T> & { reload: () => Promise<void>; setData: (d: T) => void } {
  const { intervalMs = 10_000, active = false, deps = [] } = opts
  const { name: productName } = useProduct()
  const [state, setState] = useState<State<T>>({ data: null, error: null, loading: true, refreshing: false })
  const fetcherRef = useRef(fetcher)
  fetcherRef.current = fetcher
  const alive = useRef(true)

  const reload = useCallback(async () => {
    setState((s) => (s.data === null ? s : { ...s, refreshing: true }))
    try {
      const data = await fetcherRef.current()
      if (alive.current) setState({ data, error: null, loading: false, refreshing: false })
    } catch (e) {
      if (!alive.current) return
      const msg = e instanceof ApiError ? e.message : `Could not reach ${productName}. Check your connection and try again.`
      setState((s) => ({ data: s.data, error: msg, loading: false, refreshing: false }))
    }
  }, [productName])

  useEffect(() => {
    alive.current = true
    setState((s) => ({ ...s, loading: s.data === null }))
    void reload()
    return () => {
      alive.current = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)

  useEffect(() => {
    if (!active) return
    const id = window.setInterval(() => void reload(), intervalMs)
    return () => window.clearInterval(id)
  }, [active, intervalMs, reload])

  const setData = useCallback((d: T) => setState({ data: d, error: null, loading: false, refreshing: false }), [])
  return { ...state, reload, setData }
}
