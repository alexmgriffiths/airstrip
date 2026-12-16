import { useState } from 'react'
import type { Domain, DomainStatus } from '../../api/types'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { CopyButton } from '../../ui/Actions/CopyButton'
import { Button } from '../../ui/Button/Button'
import { Chip, type ChipTone } from '../../ui/Chip/Chip'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { Input } from '../../ui/Form/Input'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import { SettingsCard } from './SettingsCard'
import './Settings.css'

const statusChip: Record<DomainStatus, { tone: ChipTone; label: string }> = {
  pending: { tone: 'warn', label: 'Setting up' },
  issuing: { tone: 'info', label: 'Waiting for the CNAME' },
  active: { tone: 'ok', label: 'Active' },
  failed: { tone: 'bad', label: 'Failed' },
}

const DOMAIN_RE = /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i

/**
 * Custom domains for a web app. The platform address comes first and cannot
 * be removed; each added domain shows where it stands and, until it is
 * active, the two DNS records to add (one routes traffic, one proves you own
 * the name so a certificate can be issued).
 */
export function DomainsSection({
  slug,
  baseDomain,
  domains,
  loading,
  error,
  onAdd,
  onRemove,
}: {
  slug: string
  baseDomain: string
  domains: Domain[] | null
  loading?: boolean
  error?: string | null
  onAdd: (domain: string) => Promise<void>
  onRemove: (domain: string) => Promise<void>
}) {
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [open, setOpen] = useState<Record<string, boolean>>({})
  const trimmed = value.trim().toLowerCase()
  const valid = DOMAIN_RE.test(trimmed)
  const dup = !!domains?.some((d) => d.domain === trimmed)
  const defaultHost = `${slug}.${baseDomain}`

  async function add() {
    if (!valid || dup) return
    setBusy(true)
    try {
      await onAdd(trimmed)
      setValue('')
      setOpen((o) => ({ ...o, [trimmed]: true }))
    } finally {
      setBusy(false)
    }
  }

  return (
    <SettingsCard
      id="domains"
      title="Domains"
      description={`The app answers on its ${baseDomain} address from the start. Add your own domain and point it at that address with one CNAME; the certificate is issued on its own once it does.`}
      note={
        <form
          className="row row--wrap"
          style={{ gap: 8 }}
          onSubmit={(e) => {
            e.preventDefault()
            void add()
          }}
        >
          <Input aria-label="Domain to add" mono value={value} onChange={(e) => setValue(e.target.value)} placeholder="app.example.com" spellCheck={false} style={{ width: 260 }} invalid={!!trimmed && (!valid || dup)} />
          <Button type="submit" variant="primary" size="sm" disabled={!valid || dup || busy} loading={busy}>
            Add
          </Button>
          {trimmed && dup && <span className="small dim">Already added.</span>}
        </form>
      }
    >
      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !domains && <SkeletonTable rows={2} cols={3} />}
      {domains && (
        <div className="domains">
          <Table>
            <thead>
              <tr>
                <th>Domain</th>
                <th>Status</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              <tr>
                <td className="is-key mono">{defaultHost}</td>
                <td>
                  <Chip tone="accent">Default</Chip>
                </td>
                <td className="is-right small dim">Always on</td>
              </tr>
              {domains.map((d) => {
                const pending = d.status !== 'active'
                const shown = open[d.domain] ?? d.status === 'pending'
                const chip = statusChip[d.status]
                return (
                  <DomainRows
                    key={d.domain}
                    domain={d}
                    chip={chip}
                    expandable={pending}
                    expanded={shown}
                    onToggle={() => setOpen((o) => ({ ...o, [d.domain]: !shown }))}
                    onRemove={() => onRemove(d.domain)}
                  />
                )
              })}
            </tbody>
          </Table>
        </div>
      )}
    </SettingsCard>
  )
}

function DomainRows({ domain: d, chip, expandable, expanded, onToggle, onRemove }: { domain: Domain; chip: { tone: ChipTone; label: string }; expandable: boolean; expanded: boolean; onToggle: () => void; onRemove: () => Promise<void> }) {
  return (
    <>
      <tr>
        <td className="is-key mono">
          {expandable ? (
            <button type="button" className="domain__toggle" aria-expanded={expanded} onClick={onToggle}>
              <span className="domain__chev" aria-hidden="true">
                {expanded ? '▾' : '▸'}
              </span>
              {d.domain}
            </button>
          ) : (
            d.domain
          )}
        </td>
        <td>
          <span className="row row--wrap" style={{ gap: 8 }}>
            <Chip tone={chip.tone}>{chip.label}</Chip>
            {d.message && <span className="small muted">{d.message}</span>}
          </span>
        </td>
        <td className="is-right">
          <ConfirmButton label="Remove" variant="ghost" question={`Stop serving ${d.domain}?`} onConfirm={onRemove} />
        </td>
      </tr>
      {expandable && expanded && (
        <tr className="domain__records">
          <td colSpan={3}>
            <div className="stack stack--sm">
              <span className="eyebrow">Add this record at your DNS provider</span>
              <Table className="domain__records-table">
                <thead>
                  <tr>
                    <th>Type</th>
                    <th>Name</th>
                    <th>Value</th>
                    <th>Purpose</th>
                  </tr>
                </thead>
                <tbody>
                  {d.records.map((r) => (
                    <tr key={r.name}>
                      <td className="mono">{r.type}</td>
                      <td>
                        <span className="row" style={{ gap: 4 }}>
                          <span className="mono truncate">{r.name}</span>
                          <CopyButton text={r.name} />
                        </span>
                      </td>
                      <td>
                        <span className="row" style={{ gap: 4 }}>
                          <span className="mono truncate">{r.value}</span>
                          <CopyButton text={r.value} />
                        </span>
                      </td>
                      <td className="small muted">{r.purpose === 'route' ? 'Sends visitors to the app' : 'Proves you own the name, so a certificate can be issued'}</td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            </div>
          </td>
        </tr>
      )}
    </>
  )
}
