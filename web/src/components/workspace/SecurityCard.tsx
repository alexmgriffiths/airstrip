import { useState } from 'react'
import type { ScanPolicy, Workspace, WorkspaceScanSettings } from '../../api/types'
import { Field } from '../../ui/Form/Field'
import { SegmentedControl } from '../../ui/SegmentedControl/SegmentedControl'
import { SettingsCard, useSectionForm } from '../settings/SettingsCard'
import './Workspace.css'

const options: { value: ScanPolicy; label: string }[] = [
  { value: 'warn', label: 'Warn' },
  { value: 'block', label: 'Block' },
]

const line: Record<ScanPolicy, string> = {
  warn: 'Warn: findings are shown on the deployment and it still goes live.',
  block: 'Block: a deployment with findings does not go live.',
}

/**
 * What every app in this workspace does about what the security scan finds:
 * warn and carry on, or keep the deployment off. Vulnerabilities and secrets
 * are set apart because they are not the same risk. Members see the choice
 * but cannot change it.
 */
export function SecurityCard({
  workspace,
  canEdit,
  onSave,
}: {
  workspace: Workspace
  canEdit: boolean
  onSave: (settings: WorkspaceScanSettings) => Promise<void>
}) {
  const f = useSectionForm(
    { scanVulnerabilities: workspace.scanVulnerabilities, scanSecrets: workspace.scanSecrets },
    `${workspace.id}:${workspace.scanVulnerabilities}:${workspace.scanSecrets}`,
  )
  const [saving, setSaving] = useState(false)
  return (
    <SettingsCard
      id="security"
      title="Security"
      description="Every build is scanned before it is deployed. This is what the findings do to the deployment."
      note="Applies to every app in this workspace, from the next deployment."
      dirty={f.dirty}
      saving={saving}
      disabled={!canEdit}
      onDiscard={f.reset}
      onSave={async () => {
        setSaving(true)
        try {
          await onSave(f.patch())
        } finally {
          setSaving(false)
        }
      }}
    >
      <Field label="Vulnerabilities" hint={canEdit ? undefined : 'Only workspace owners and admins can change this.'}>
        <div className="ws-scan__row">
          <SegmentedControl
            ariaLabel="Vulnerabilities"
            value={f.form.scanVulnerabilities}
            onChange={(v) => f.set('scanVulnerabilities', v)}
            options={options}
            disabled={!canEdit}
          />
          <span className="ws-scan__line">{line[f.form.scanVulnerabilities]}</span>
        </div>
      </Field>
      <Field label="Secrets">
        <div className="ws-scan__row">
          <SegmentedControl
            ariaLabel="Secrets"
            value={f.form.scanSecrets}
            onChange={(v) => f.set('scanSecrets', v)}
            options={options}
            disabled={!canEdit}
          />
          <span className="ws-scan__line">{line[f.form.scanSecrets]}</span>
        </div>
      </Field>
      <p className="ws-scan__note">
        Secrets are credentials found in the repository itself, such as an access key checked into a file; blocking them is the
        default. A workspace owner or admin can deploy a single blocked deployment anyway from its entry in the app's
        Deployments tab.
      </p>
    </SettingsCard>
  )
}
