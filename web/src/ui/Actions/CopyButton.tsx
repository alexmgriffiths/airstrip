import { useState } from 'react'
import { Button, type ButtonSize } from '../Button/Button'

/** Copies `text` to the clipboard and says so for a moment. */
export function CopyButton({ text, label = 'Copy', size = 'sm' }: { text: string; label?: string; size?: ButtonSize }) {
  const [done, setDone] = useState(false)
  return (
    <Button
      variant="ghost"
      size={size}
      aria-label={`${label} ${text}`}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text)
          setDone(true)
          window.setTimeout(() => setDone(false), 1500)
        } catch {
          /* clipboard blocked; nothing to do */
        }
      }}
    >
      {done ? 'Copied' : label}
    </Button>
  )
}
