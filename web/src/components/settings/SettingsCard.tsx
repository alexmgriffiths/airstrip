import { useEffect, useState, type ReactNode } from 'react'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardFooter } from '../../ui/Card/Card'
import './Settings.css'

/**
 * Local form state for one settings section. Resets whenever `resetKey`
 * changes (the page passes the app's updatedAt, so a saved or externally
 * changed app refreshes every section). `patch` is only the changed keys.
 */
export function useSectionForm<T extends Record<string, unknown>>(initial: T, resetKey: unknown) {
  const [form, setForm] = useState<T>(initial)
  const [base, setBase] = useState<T>(initial)
  useEffect(() => {
    setForm(initial)
    setBase(initial)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [resetKey])
  const set = <K extends keyof T>(k: K, v: T[K]) => setForm((f) => ({ ...f, [k]: v }))
  const dirty = JSON.stringify(form) !== JSON.stringify(base)
  const patch = (): Partial<T> => {
    const out: Partial<T> = {}
    for (const k of Object.keys(form) as (keyof T)[]) if (form[k] !== base[k]) out[k] = form[k]
    return out
  }
  return { form, set, dirty, patch, reset: () => setForm(base) }
}

/**
 * One section of the settings page: a card with a title, an explanation,
 * the controls, and its own Save in the footer so each change is saved and
 * explained where it is made.
 */
export function SettingsCard({
  id,
  title,
  description,
  children,
  note,
  tone = 'default',
  dirty,
  saving,
  onSave,
  onDiscard,
  saveLabel = 'Save',
  disabled,
  actions,
}: {
  id: string
  title: string
  description?: ReactNode
  children?: ReactNode
  /** Footer text on the left, e.g. "Applies on the next deployment." */
  note?: ReactNode
  tone?: 'default' | 'info' | 'danger'
  dirty?: boolean
  saving?: boolean
  onSave?: () => void | Promise<void>
  onDiscard?: () => void
  saveLabel?: string
  disabled?: boolean
  /** Custom footer actions instead of Save / Discard. */
  actions?: ReactNode
}) {
  return (
    <Card id={id} tone={tone === 'danger' ? 'danger' : 'default'} className="settings-card">
      <CardBody className="stack stack--lg">
        <div className="settings-card__head">
          <h2 className="settings-card__title">{title}</h2>
          {description && <p className="settings-card__desc">{description}</p>}
        </div>
        {children}
      </CardBody>
      {(note || onSave || actions) && (
        <CardFooter note={note} tone={tone}>
          {actions}
          {onSave && (
            <>
              {dirty && onDiscard && (
                <Button variant="ghost" size="sm" onClick={onDiscard} disabled={saving}>
                  Discard
                </Button>
              )}
              <Button variant="primary" size="sm" onClick={() => void onSave()} disabled={!dirty || disabled} loading={saving}>
                {saveLabel}
              </Button>
            </>
          )}
        </CardFooter>
      )}
    </Card>
  )
}
