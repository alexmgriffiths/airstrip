import { useState } from 'react'
import { Button, type ButtonSize, type ButtonVariant } from '../Button/Button'
import { Input } from '../Form/Input'
import './Actions.css'

/**
 * A button that turns into an inline "question? Yes / No" the first time it
 * is pressed. Lighter than a modal for reversible-ish actions.
 *
 * For the ones that cannot be undone, `confirmWord` asks for that word to be
 * typed first: the name of the workspace, or of the account. Nothing happens
 * until it matches.
 */
export function ConfirmButton({
  label,
  question = 'Are you sure?',
  confirmWord,
  confirmHint,
  onConfirm,
  variant = 'secondary',
  size = 'sm',
  disabled,
}: {
  label: string
  question?: string
  /** When set, the word that has to be typed before the action can run. */
  confirmWord?: string
  /** What to say above the box; defaults to naming the word. */
  confirmHint?: string
  onConfirm: () => void | Promise<void>
  variant?: ButtonVariant
  size?: ButtonSize
  disabled?: boolean
}) {
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [typed, setTyped] = useState('')

  const stop = () => {
    setAsking(false)
    setTyped('')
  }

  if (!asking) {
    return (
      <Button variant={variant} size={size} disabled={disabled} onClick={() => setAsking(true)}>
        {label}
      </Button>
    )
  }

  const matched = !confirmWord || typed.trim() === confirmWord
  const go = async () => {
    setBusy(true)
    try {
      await onConfirm()
    } finally {
      setBusy(false)
      stop()
    }
  }

  const buttons = (
    <>
      <Button variant={variant === 'danger' ? 'danger' : 'primary'} size={size} loading={busy} disabled={!matched} onClick={() => void go()}>
        {confirmWord ? label : 'Yes'}
      </Button>
      <Button variant="ghost" size={size} onClick={stop} disabled={busy}>
        {confirmWord ? 'Cancel' : 'No'}
      </Button>
    </>
  )

  if (!confirmWord) {
    return (
      <span className="confirm" role="group" aria-label={question}>
        <span className="confirm__q">{question}</span>
        {buttons}
      </span>
    )
  }
  return (
    <span className="confirm confirm--typed" role="group" aria-label={question}>
      <span className="confirm__q">{question}</span>
      <span className="confirm__hint">{confirmHint ?? `Type ${confirmWord} to confirm.`}</span>
      <span className="confirm__row">
        <Input
          aria-label={confirmHint ?? `Type ${confirmWord} to confirm`}
          className="confirm__input"
          value={typed}
          mono
          autoFocus
          autoComplete="off"
          spellCheck={false}
          placeholder={confirmWord}
          onChange={(e) => setTyped(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && matched && !busy) void go()
            if (e.key === 'Escape') stop()
          }}
        />
        {buttons}
      </span>
    </span>
  )
}
