import { useState } from 'react'

/**
 * A button that turns into an inline "Sure? Yes / No" the first time it is
 * pressed. Lighter than a modal for reversible-ish actions.
 */
export function ConfirmButton({
  label,
  question = 'Are you sure?',
  onConfirm,
  className = 'btn btn--sm',
  disabled,
}: {
  label: string
  question?: string
  onConfirm: () => void | Promise<void>
  className?: string
  disabled?: boolean
}) {
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)

  if (!asking) {
    return (
      <button type="button" className={className} disabled={disabled} onClick={() => setAsking(true)}>
        {label}
      </button>
    )
  }
  return (
    <span className="confirm">
      <span className="muted">{question}</span>
      <button
        type="button"
        className="btn btn--sm btn--primary"
        disabled={busy}
        onClick={async () => {
          setBusy(true)
          try {
            await onConfirm()
          } finally {
            setBusy(false)
            setAsking(false)
          }
        }}
      >
        Yes
      </button>
      <button type="button" className="btn btn--sm btn--ghost" onClick={() => setAsking(false)}>
        No
      </button>
    </span>
  )
}
