import { useState } from 'react'
import { Button, type ButtonSize, type ButtonVariant } from '../Button/Button'
import './Actions.css'

/**
 * A button that turns into an inline "question? Yes / No" the first time it
 * is pressed. Lighter than a modal for reversible-ish actions.
 */
export function ConfirmButton({
  label,
  question = 'Are you sure?',
  onConfirm,
  variant = 'secondary',
  size = 'sm',
  disabled,
}: {
  label: string
  question?: string
  onConfirm: () => void | Promise<void>
  variant?: ButtonVariant
  size?: ButtonSize
  disabled?: boolean
}) {
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)

  if (!asking) {
    return (
      <Button variant={variant} size={size} disabled={disabled} onClick={() => setAsking(true)}>
        {label}
      </Button>
    )
  }
  return (
    <span className="confirm" role="group" aria-label={question}>
      <span className="confirm__q">{question}</span>
      <Button
        variant={variant === 'danger' ? 'danger' : 'primary'}
        size={size}
        loading={busy}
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
      </Button>
      <Button variant="ghost" size={size} onClick={() => setAsking(false)} disabled={busy}>
        No
      </Button>
    </span>
  )
}
