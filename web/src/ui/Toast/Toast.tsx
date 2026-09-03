import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'
import './Toast.css'

type Toast = { id: number; text: string; kind: 'info' | 'error' }

export type ToastApi = {
  notify: (text: string) => void
  fail: (text: string) => void
}

const ToastContext = createContext<ToastApi | null>(null)

/** Bottom-right transient messages. `notify` for outcomes, `fail` for errors. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<Toast[]>([])
  const seq = useRef(0)

  const push = useCallback((text: string, kind: Toast['kind']) => {
    const id = ++seq.current
    setItems((s) => [...s, { id, text, kind }])
    window.setTimeout(() => setItems((s) => s.filter((t) => t.id !== id)), kind === 'error' ? 7000 : 4000)
  }, [])

  const value = useMemo<ToastApi>(() => ({ notify: (t) => push(t, 'info'), fail: (t) => push(t, 'error') }), [push])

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
          <span className="grow">{t.text}</span>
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
