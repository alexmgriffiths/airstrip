import { useState } from 'react'
import { ApiError } from '../../api/client'
import { clockShort, relativeTime } from '../../lib/time'

/**
 * When the resume route can be used again, in words. The control plane sends
 * `retryAfter` as a timestamp; a plain number of seconds is read as one too,
 * so either shape reads sensibly.
 */
export function retryAfterText(value: unknown): string | null {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return clockShort(new Date(Date.now() + value * 1000).toISOString())
  }
  if (typeof value !== 'string' || !value) return null
  const at = new Date(value)
  if (Number.isNaN(at.getTime())) return null
  return clockShort(at.toISOString())
}

/** The same, as "in about 6 hours" for a sentence that already names the clock time. */
export function retryAfterRelative(value: unknown): string | null {
  if (typeof value === 'number' && Number.isFinite(value)) return relativeTime(new Date(Date.now() + value * 1000).toISOString())
  if (typeof value !== 'string' || !value) return null
  const at = new Date(value)
  return Number.isNaN(at.getTime()) ? null : relativeTime(at.toISOString())
}

/**
 * Running "Resume now" and keeping what came back. A 429 means it was already
 * used in the last 24 hours: its message is kept as is, with the time it can
 * be used again added.
 */
export function useResume(onResume?: () => Promise<void>) {
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState<string | null>(null)

  async function run() {
    if (!onResume) return
    setBusy(true)
    setRefused(null)
    try {
      await onResume()
    } catch (e) {
      if (e instanceof ApiError && e.status === 429) {
        const at = retryAfterText(e.data.retryAfter)
        setRefused(at ? `${e.message} You can resume it again at ${at}.` : e.message)
      } else {
        setRefused(e instanceof Error ? e.message : 'Could not resume the database.')
      }
    } finally {
      setBusy(false)
    }
  }

  return { busy, refused, run }
}
