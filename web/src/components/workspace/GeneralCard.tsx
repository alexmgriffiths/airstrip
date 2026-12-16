import { useState } from 'react'
import type { Workspace } from '../../api/types'
import { Field } from '../../ui/Form/Field'
import { Input } from '../../ui/Form/Input'
import { SettingsCard, useSectionForm } from '../settings/SettingsCard'
import './Workspace.css'

/** Name (editable), slug (read only), and where apps get their addresses. */
export function GeneralCard({ workspace, baseDomain, canEdit, onRename }: { workspace: Workspace; baseDomain: string; canEdit: boolean; onRename: (name: string) => Promise<void> }) {
  const f = useSectionForm({ name: workspace.name }, workspace.name)
  const [saving, setSaving] = useState(false)
  return (
    <SettingsCard
      id="general"
      title="General"
      description="The name is what people see in the switcher; the slug is fixed."
      dirty={f.dirty}
      saving={saving}
      disabled={!canEdit}
      onDiscard={f.reset}
      onSave={async () => {
        setSaving(true)
        try {
          await onRename(f.form.name.trim())
        } finally {
          setSaving(false)
        }
      }}
    >
      <Field label="Name" htmlFor="ws-name" hint={canEdit ? undefined : 'Only workspace owners and admins can rename it.'}>
        <Input id="ws-name" value={f.form.name} onChange={(e) => f.set('name', e.target.value)} maxLength={60} disabled={!canEdit} />
      </Field>
      <Field label="Slug" htmlFor="ws-slug">
        <Input id="ws-slug" mono value={workspace.slug} readOnly />
      </Field>
      <p className="ws-general__addr">
        Apps in this workspace get an address like <span className="mono">{'{app-name}'}-xxxx.{baseDomain}</span>; custom domains are added per app under its Settings.
      </p>
    </SettingsCard>
  )
}
