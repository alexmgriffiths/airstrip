import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'
import './Toast.css'

type Toast = { id: number; text: string; reference?: string; kind: 'info' | 'error' }

/** An error with something to quote to support (see `failure()` in src/api/client.ts). */
export type ToastFailure = { text: string; reference?: string }

export type ToastApi = {
  notify: (text: string) => void
  /** A string, or `{ text, reference }` to show "Reference: {reference}" under the message. */
  fail: (failure: string | ToastFailure) => void
}

const ToastContext = createContext<ToastApi | null>(null)

/** Bottom-right transient messages. `notify` for outcomes, `fail` for errors. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<Toast[]>([])
  const seq = useRef(0)

  const push = useCallback((text: string, kind: Toast['kind'], reference?: string) => {
    const id = ++seq.current
    setItems((s) => [...s, { id, text, reference, kind }])
    window.setTimeout(() => setItems((s) => s.filter((t) => t.id !== id)), kind === 'error' ? 7000 : 4000)
  }, [])

  const value = useMemo<ToastApi>(
    () => ({
      notify: (t) => push(t, 'info'),
      fail: (f) => (typeof f === 'string' ? push(f, 'error') : push(f.text, 'error', f.reference)),
    }),
    [push],
  )

  return (
    <ToastContext.Provider value={value}>
      {children}
      <ToastList items={items} onDismiss={(id) => setItems((s) => s.filter((x) => x.id !== id))} />
    </ToastContext.Provider>
  )
}

export function ToastList({ items, onDismiss }: { items: Toast[]; onDismiss: (id: number) => void }) {
  return (
    <div className="toasts" role="status" aria-live="polite">
      {items.map((t) => (
        <div key={t.id} className={`toast${t.kind === 'error' ? ' toast--error' : ''}`}>
          <span className="grow">
            {t.text}
            {t.reference && <span className="toast__ref">Reference: {t.reference}</span>}
          </span>
          <button type="button" className="toast__close" aria-label="Dismiss" onClick={() => onDismiss(t.id)}>
            ×
          </button>
        </div>
      ))}
    </div>
  )
}

export function useToast(): ToastApi {
  const t = useContext(ToastContext)
  if (!t) throw new Error('useToast must be used inside ToastProvider')
  return t
}
