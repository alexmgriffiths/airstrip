import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import type { App, Builder, Cpu, EnvVar, Replicas, Runtime, UpdateApp } from '../../api/types'
import { useFlag } from '../../lib/features'
import { setting } from '../../lib/format'
import { atCeiling, cpuLabel, memoryLabel, reliableLimits } from '../../lib/limits'
import { choiceFor, hasServer, runtimeHint, runtimeLabel } from '../../lib/runtime'
import { useMeta } from '../../lib/session'
import { useProduct } from '../../lib/product'
import { dateTime, relativeTime } from '../../lib/time'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { Button } from '../../ui/Button/Button'
import { Chip } from '../../ui/Chip/Chip'
import { ErrorNote, Notice } from '../../ui/Feedback/Feedback'
import { Field } from '../../ui/Form/Field'
import { Input, Select, Textarea } from '../../ui/Form/Input'
import { Switch } from '../../ui/Form/Switch'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import { CeilingNote } from './CeilingNote'
import { SettingsCard, useSectionForm } from './SettingsCard'
import { TierControl } from './TierControl'

export type SaveApp = (patch: UpdateApp) => Promise<void>

export const builderOptions: { value: Builder; label: string; hint: string }[] = [
  { value: 'buildpacks', label: 'Auto-detect (buildpacks)', hint: 'For apps that run a server: Next.js, Node, Python, Go.' },
  { value: 'static', label: 'Static site', hint: 'Build once, serve the output folder. Vite, Create React App, plain HTML.' },
  { value: 'dockerfile', label: 'Dockerfile', hint: 'Use the Dockerfile in the repo exactly as written.' },
]

// ---------- General ----------

export function GeneralSection({ app, onSave }: { app: App; onSave: SaveApp }) {
  const f = useSectionForm({ rootDir: app.rootDir, healthPath: app.healthPath }, app.updatedAt)
  const [saving, setSaving] = useState(false)
  return (
    <SettingsCard
      id="general"
      title="General"
      description="The name is the address and can't change. Everything else here applies on the next deployment."
      note="Applies on the next deployment."
      dirty={f.dirty}
      saving={saving}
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
      <Field label="Name" htmlFor="g-name" hint={app.url}>
        <Input id="g-name" mono value={app.name} disabled readOnly />
      </Field>
      <div className="grid-2">
        <Field label="Root folder" htmlFor="g-root" hint="For monorepos. Empty means the repo root.">
          <Input id="g-root" mono value={f.form.rootDir} placeholder="apps/site" onChange={(e) => f.set('rootDir', e.target.value.replace(/^\/+/, ''))} />
        </Field>
        <Field label="Health check path" htmlFor="g-health" hint="Must answer 200 once the app is up.">
          <Input id="g-health" mono value={f.form.healthPath} onChange={(e) => f.set('healthPath', e.target.value)} />
        </Field>
      </div>
    </SettingsCard>
  )
}

// ---------- Build ----------

export function BuildSection({ app, onSave }: { app: App; onSave: SaveApp }) {
  const product = useProduct()
  const f = useSectionForm(
    { runtime: app.runtime, builder: app.builder, buildCommand: app.buildCommand, startCommand: app.startCommand, outputDir: app.outputDir, port: app.port },
    app.updatedAt,
  )
  const [saving, setSaving] = useState(false)
  const hint = builderOptions.find((b) => b.value === f.form.builder)?.hint
  const runtimes: Runtime[] = ['static', 'serverless', 'container']
  return (
    <SettingsCard
      id="build"
      title="Build and run"
      description={`How ${product.name} turns the repository into something that serves: static files, functions, or a container.`}
      note="Applies on the next deployment."
      dirty={f.dirty}
      saving={saving}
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
      <Field
        label="How it runs"
        htmlFor="b-runtime"
        hint={
          app.kind === 'job'
            ? 'A scheduled job runs its command as a container.'
            : `${f.form.runtime === app.runtime ? '' : 'Saving builds the live commit again for the new runtime. '}${app.detectedRuntime ? `Detected: ${runtimeLabel[app.detectedRuntime]}. ` : ''}${runtimeHint(f.form.runtime, app.framework, app.runtimeReason)}`
        }
      >
        <Select id="b-runtime" value={f.form.runtime} disabled={app.kind === 'job'} onChange={(e) => f.set('runtime', e.target.value as Runtime)}>
          {runtimes.map((r) => {
            const c = choiceFor(app.runtimes, r)
            return (
              <option key={r} value={r} disabled={!c.ok && r !== app.runtime} title={c.reason}>
                {runtimeLabel[r]}
                {!c.ok && r !== app.runtime ? ` — ${c.reason}` : ''}
              </option>
            )
          })}
        </Select>
      </Field>
      <Field label="How to build it" htmlFor="b-builder" hint={hint}>
        <Select id="b-builder" value={f.form.builder} onChange={(e) => f.set('builder', e.target.value as Builder)}>
          {builderOptions.map((b) => (
            <option key={b.value} value={b.value}>
              {b.label}
            </option>
          ))}
        </Select>
      </Field>
      {f.form.builder !== 'dockerfile' && (
        <div className="grid-2">
          <Field label="Build command" htmlFor="b-build" hint="Runs once during the build. Leave empty if there's nothing to build.">
            <Input id="b-build" mono value={f.form.buildCommand} placeholder="npm run build" onChange={(e) => f.set('buildCommand', e.target.value)} />
          </Field>
          {f.form.builder === 'static' ? (
            <Field label="Output folder" htmlFor="b-out" hint="Where the built site ends up.">
              <Input id="b-out" mono value={f.form.outputDir} placeholder="dist" onChange={(e) => f.set('outputDir', e.target.value)} />
            </Field>
          ) : (
            <Field label={app.kind === 'job' ? 'Command' : 'Start command'} htmlFor="b-start" hint={app.kind === 'job' ? 'Runs on the schedule, then exits. Empty runs the image as built.' : 'Must listen on the port below.'}>
              <Input id="b-start" mono value={f.form.startCommand} placeholder={app.kind === 'job' ? 'python sync.py' : 'npm start'} onChange={(e) => f.set('startCommand', e.target.value)} />
            </Field>
          )}
        </div>
      )}
      {app.kind !== 'job' && (
      <Field label="Port" htmlFor="b-port" hint={f.form.builder === 'dockerfile' ? 'What the container listens on.' : 'Always 8080 for buildpacks.'}>
        <Input
          id="b-port"
          mono
          type="number"
          min={1024}
          max={65535}
          value={f.form.port}
          disabled={f.form.builder !== 'dockerfile'}
          onChange={(e) => f.set('port', Number(e.target.value))}
          style={{ maxWidth: 160 }}
        />
      </Field>
      )}
    </SettingsCard>
  )
}

// ---------- Sign-in ----------

export function SignInSection({ app, gating, workspaceAdmin, onSave }: { app: App; gating: boolean; workspaceAdmin: boolean; onSave: SaveApp }) {
  const f = useSectionForm({ requireAuth: app.requireAuth }, app.updatedAt)
  const [saving, setSaving] = useState(false)
  const willRedeploy = f.dirty && app.latestDeployment !== null && app.status === 'active'
  // Every app requires sign-in unless a workspace admin decides otherwise: a
  // member can turn it on, never off.
  const locked = gating && app.requireAuth && !workspaceAdmin
  return (
    <SettingsCard
      id="signin"
      title="Sign-in"
      description="Every app is behind sign-in unless an admin makes it public. The app receives the signed-in person's email in a header."
      tone={willRedeploy ? 'info' : 'default'}
      note={
        willRedeploy
          ? `Saving redeploys ${app.name} right away so the change takes effect. It stays reachable during the rollout.${f.form.requireAuth ? ' The very first sign-in can take a minute to start working.' : ' Anyone on the internet will be able to open it.'}`
          : locked
            ? "Making an app public is a workspace admin's call. Ask a workspace admin if this app should be reachable without signing in."
            : 'Changing this redeploys the app.'
      }
      dirty={f.dirty}
      saving={saving}
      disabled={!gating || locked}
      saveLabel={willRedeploy ? 'Save and redeploy' : 'Save'}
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
      {!gating && <Notice tone="accent">Not available yet: an admin needs to finish the sign-in setup.</Notice>}
      {gating && !app.requireAuth && <Notice tone="warn">This app is public: anyone on the internet can open it. Turning sign-in on is one save.</Notice>}
      <Switch
        checked={f.form.requireAuth && gating}
        disabled={!gating || locked}
        onChange={(v) => f.set('requireAuth', v)}
        label="Require sign-in"
        hint={
          workspaceAdmin
            ? 'Off makes the app reachable by anyone on the internet. Only workspace admins can do that, and it is recorded in the activity log. Sign-in fails in Firefox private windows; that is a browser limitation.'
            : 'Visitors must sign in before the app answers. Sign-in fails in Firefox private windows; that is a browser limitation.'
        }
      />
    </SettingsCard>
  )
}

// ---------- Size ----------

export function SizeSection({ app, onSave }: { app: App; onSave: SaveApp }) {
  const f = useSectionForm({ cpu: app.cpu, memoryMb: app.memoryMb, replicas: app.replicas, tier: app.tier ?? 'standard' }, app.updatedAt)
  const [saving, setSaving] = useState(false)
  // Without the flag, every app is Standard and the control stays out of sight.
  const tierFlag = useFlag('reliable-tier')
  const meta = useMeta()
  const max = app.limits
  // What Reliable would allow instead, for the controls already at their ceiling.
  const up = tierFlag ? reliableLimits(meta, app) : null
  const ceilings = app.kind === 'job' ? `${cpuLabel(max.cpu)} and ${memoryLabel(max.memoryMb)}` : `${cpuLabel(max.cpu)}, ${memoryLabel(max.memoryMb)} and ${max.replicas} ${max.replicas === 1 ? 'instance' : 'instances'}`
  return (
    <SettingsCard
      id="size"
      title="Size and scale"
      description={
        app.kind === 'job'
          ? `What each run gets. On ${app.tier === 'reliable' ? 'Reliable' : 'Standard'} the ceilings are ${ceilings}.`
          : `Defaults are enough for most internal tools. On ${app.tier === 'reliable' ? 'Reliable' : 'Standard'} the ceilings are ${ceilings}.`
      }
      note="Saving redeploys the app right away with its current image, so the new size (or zero instances) takes effect now."
      dirty={f.dirty}
      saving={saving}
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
      <div className="grid-3">
        <Field label="CPU" htmlFor="s-cpu" hint={up && atCeiling(f.form.cpu, max.cpu) ? <CeilingNote>{cpuLabel(up.cpu)}</CeilingNote> : undefined}>
          <Select id="s-cpu" value={f.form.cpu} onChange={(e) => f.set('cpu', Number(e.target.value) as Cpu)}>
            <option value={256} disabled={max.cpu < 256}>
              ¼ vCPU
            </option>
            <option value={512} disabled={max.cpu < 512}>
              ½ vCPU
            </option>
            <option value={1024} disabled={max.cpu < 1024}>
              1 vCPU
            </option>
          </Select>
        </Field>
        <Field label="Memory" htmlFor="s-mem" hint={up && atCeiling(f.form.memoryMb, max.memoryMb) ? <CeilingNote>{memoryLabel(up.memoryMb)}</CeilingNote> : undefined}>
          <Select id="s-mem" value={f.form.memoryMb} onChange={(e) => f.set('memoryMb', Number(e.target.value))}>
            <option value={512} disabled={max.memoryMb < 512}>
              512 MB
            </option>
            <option value={1024} disabled={max.memoryMb < 1024}>
              1 GB
            </option>
            <option value={2048} disabled={max.memoryMb < 2048}>
              2 GB
            </option>
          </Select>
        </Field>
        {app.kind !== 'job' && (
          <Field
            label="Instances"
            htmlFor="s-rep"
            hint={
              up && atCeiling(f.form.replicas, max.replicas) ? (
                <CeilingNote>{up.replicas} instances</CeilingNote>
              ) : (
                '0 pauses the app without deleting it. 2 gives zero-downtime restarts.'
              )
            }
          >
            <Select id="s-rep" value={f.form.replicas} onChange={(e) => f.set('replicas', Number(e.target.value) as Replicas)}>
              <option value={0}>0 (paused)</option>
              <option value={1} disabled={max.replicas < 1}>
                1
              </option>
              <option value={2} disabled={max.replicas < 2}>
                2
              </option>
            </Select>
          </Field>
        )}
      </div>
      <div id="tier">
        <Field label="Tier" hint={app.runtime === 'serverless' ? 'Standard lets the app go cold between requests; Reliable keeps one copy warm so nobody waits.' : app.runtime === 'static' ? 'A static site is served from the edge on every tier.' : 'Standard runs on spare capacity and may restart now and then; Reliable stays on dedicated capacity.'}>
          {tierFlag && <TierControl value={f.form.tier} onChange={(v) => f.set('tier', v)} runtime={app.runtime} />}
        </Field>
      </div>
    </SettingsCard>
  )
}

// ---------- Variables ----------

const KEY_RE = /^[A-Z][A-Z0-9_]{0,63}$/

export function parseDotEnv(text: string): Record<string, string> | string {
  const out: Record<string, string> = {}
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line || line.startsWith('#')) continue
    const i = line.indexOf('=')
    if (i <= 0) return `Can't read “${line}”. Use KEY=value, one per line.`
    const k = line.slice(0, i).trim()
    let v = line.slice(i + 1).trim()
    if ((v.startsWith('"') && v.endsWith('"')) || (v.startsWith("'") && v.endsWith("'"))) v = v.slice(1, -1)
    if (!KEY_RE.test(k)) return `“${k}” isn't a valid name. Uppercase letters, numbers and underscores.`
    out[k] = v
  }
  if (Object.keys(out).length === 0) return 'Nothing to save.'
  return out
}

export function VariablesSection({
  vars,
  loading,
  error,
  onSave,
  onRemove,
}: {
  vars: EnvVar[] | null
  loading?: boolean
  error?: string | null
  onSave: (vars: Record<string, string>) => Promise<void>
  onRemove: (key: string) => Promise<void>
}) {
  const [mode, setMode] = useState<'one' | 'bulk'>('one')
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [bulk, setBulk] = useState('')
  const [bulkErr, setBulkErr] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const keyErr = key && !KEY_RE.test(key) ? 'Uppercase letters, numbers and underscores; start with a letter.' : null

  async function save(v: Record<string, string>) {
    setSaving(true)
    try {
      await onSave(v)
      setKey('')
      setValue('')
      setBulk('')
    } finally {
      setSaving(false)
    }
  }

  const canSave = mode === 'one' ? !!key && !keyErr : !!bulk.trim()

  return (
    <SettingsCard
      id="variables"
      title="Variables"
      description="Environment variables for builds and the running app. Public frontend variables are embedded in the built site. Values are encrypted the moment you save them and never shown again, so keep your own copy."
      note="Applies on the next deployment."
      actions={
        <>
          <Button variant="ghost" size="sm" onClick={() => setMode(mode === 'one' ? 'bulk' : 'one')}>
            {mode === 'one' ? 'Paste a .env instead' : 'Add one at a time'}
          </Button>
          <Button
            variant="primary"
            size="sm"
            disabled={!canSave}
            loading={saving}
            onClick={() => {
              if (mode === 'one') return void save({ [key]: value })
              const parsed = parseDotEnv(bulk)
              if (typeof parsed === 'string') return setBulkErr(parsed)
              setBulkErr(null)
              void save(parsed)
            }}
          >
            {mode === 'one' ? 'Save variable' : 'Save all'}
          </Button>
        </>
      }
    >
      {mode === 'one' ? (
        <div className="grid-2">
          <Field label="Name" htmlFor="v-key" error={keyErr}>
            <Input
              id="v-key"
              mono
              invalid={!!keyErr}
              value={key}
              onChange={(e) => setKey(e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_'))}
              placeholder="API_KEY"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <Field label="Value" htmlFor="v-val">
            <Input id="v-val" mono type="password" value={value} onChange={(e) => setValue(e.target.value)} autoComplete="off" />
          </Field>
        </div>
      ) : (
        <Field label="KEY=value, one per line" htmlFor="v-bulk" error={bulkErr} hint="Lines starting with # are ignored. Quotes around values are removed.">
          <Textarea id="v-bulk" mono rows={6} value={bulk} onChange={(e) => setBulk(e.target.value)} spellCheck={false} style={{ maxWidth: 'none' }} />
        </Field>
      )}

      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !vars && <SkeletonTable rows={3} cols={2} />}
      {vars && vars.length === 0 && <p className="dim small">No variables yet.</p>}
      {vars && vars.length > 0 && (
        <div style={{ margin: '0 -18px -18px', borderTop: '1px solid var(--line)' }}>
          <Table>
            <thead>
              <tr>
                <th>Name</th>
                <th>Last changed</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {vars.map((v) => (
                <tr key={v.key}>
                  <td className="is-key">{v.key}</td>
                  <td className="small muted">
                    {relativeTime(v.updatedAt)} by {v.updatedBy}
                  </td>
                  <td className="is-right">
                    <ConfirmButton label="Remove" variant="ghost" question={`Remove ${v.key}?`} onConfirm={() => onRemove(v.key)} />
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        </div>
      )}
    </SettingsCard>
  )
}

// ---------- Notifications ----------

export function NotificationsSection({ app, configured, onChange }: { app: App; configured: boolean; onChange: (on: boolean) => Promise<void> }) {
  const [busy, setBusy] = useState(false)
  const [on, setOn] = useState(app.notify)
  useEffect(() => setOn(app.notify), [app.notify])
  return (
    <SettingsCard
      id="notifications"
      title="Notifications"
      description="Deployment updates for every app in the workspace go to the Slack channel an admin set up: started, live, failed and rolled back, with the commit and phases."
      note={configured ? 'The channel is configured under Workspace settings → Notifications.' : 'No Slack channel is configured yet; an admin can add one under Workspace settings → Notifications.'}
    >
      <Switch
        checked={on}
        disabled={busy}
        onChange={async (v) => {
          setOn(v) // flip now, revert if the save fails
          setBusy(true)
          try {
            await onChange(v)
          } catch {
            setOn(!v)
          } finally {
            setBusy(false)
          }
        }}
        label="Post this app's deployments to Slack"
        hint="Turn off for a noisy app; nothing else changes."
      />
    </SettingsCard>
  )
}

// ---------- Add-ons ----------

const RETENTION: { days: number; label: string }[] = [
  { days: 30, label: '30 days' },
  { days: 90, label: '90 days' },
  { days: 365, label: '1 year' },
  { days: 0, label: 'Keep forever' },
]

export function AddOnsSection({
  app,
  onProvisionDatabase,
  onCache,
  onFlushCache,
  onStorage,
}: {
  app: App
  onProvisionDatabase: () => Promise<void>
  onCache: (enable: boolean) => Promise<void>
  /** Empties Redis by restarting the app. Optional so stories can omit it. */
  onFlushCache?: () => Promise<void>
  onStorage: (enable: boolean, retentionDays: number) => Promise<void>
}) {
  const meta = useMeta()
  const tierFlag = useFlag('reliable-tier')
  // What Reliable would give the database, when the app is still on Standard.
  const dbUpgrade = tierFlag ? reliableLimits(meta, app) : null
  const [busy, setBusy] = useState<string | null>(null)
  const [days, setDays] = useState<number>(app.hasStorage ? app.storageRetentionDays : 90)
  const locked = app.status === 'deleting'
  const run = async (what: string, fn: () => Promise<void>) => {
    setBusy(what)
    try {
      await fn()
    } finally {
      setBusy(null)
    }
  }
  const retentionChanged = app.hasStorage && days !== app.storageRetentionDays
  // What the runtime rules out, said on the control rather than hidden.
  const noServer = !hasServer(app.runtime)
  const noRedis = app.runtime !== 'container'
  const noServerWhy = 'A static site runs nothing to hand this to. Switch the app to Serverless or Container under Build and run to add it.'
  const noRedisWhy = 'Redis runs inside a server. Switch this app to Container under Build and run to add it.'

  return (
    <SettingsCard
      id="addons"
      title="Add-ons"
      description="Private resources for this app only. Each one is handed to the app as an environment variable; nothing else can reach them."
      note="Adding, removing or flushing an add-on redeploys the app and is recorded in the activity log."
    >
      <div className="addons">
        <div className={`addon${app.hasDatabase ? ' addon--wide' : ''}`}>
          <div className="addon__text">
            <span className="addon__name">
              Postgres {app.hasDatabase && <Chip tone="ok">Attached</Chip>}
            </span>
            <span className="addon__desc">
              {app.hasDatabase ? (
                <>
                  Your own Postgres database, as <code>DATABASE_URL</code>. Browse it on the <Link to={`/apps/${app.name}/database`}>Database tab</Link>.
                </>
              ) : (
                <>
                  One click creates a private database and role and sets <code>DATABASE_URL</code>. Most frameworks pick it up with no
                  configuration.
                </>
              )}
            </span>
            {app.hasDatabase && app.database && (
              <>
                <div className="addon__facts addon__facts--4">
                  <div>
                    <span className="addon__fact-l">Connections</span>
                    <span className="addon__fact-v">{app.limits.dbConnections}</span>
                  </div>
                  <div>
                    <span className="addon__fact-l">Storage</span>
                    <span className="addon__fact-v">{app.limits.dbStorageGb} GB</span>
                  </div>
                  <div>
                    <span className="addon__fact-l">Statement time</span>
                    <span className="addon__fact-v">{setting(app.database.limits.statementTimeout)}</span>
                  </div>
                  <div>
                    <span className="addon__fact-l">Idle transaction</span>
                    <span className="addon__fact-v">{setting(app.database.limits.idleTransaction)}</span>
                  </div>
                </div>
                {dbUpgrade && (
                  <span className="addon__more">
                    <CeilingNote to={`/apps/${app.name}/settings#tier`}>
                      {dbUpgrade.dbConnections} connections and {dbUpgrade.dbStorageGb} GB
                    </CeilingNote>
                  </span>
                )}
              </>
            )}
          </div>
          <div className="addon__actions">
            {!app.hasDatabase && (
              <Button size="sm" variant="primary" loading={busy === 'db'} disabled={locked || noServer} title={noServer ? noServerWhy : undefined} onClick={() => void run('db', onProvisionDatabase)}>
                Create database
              </Button>
            )}
            {!app.hasDatabase && noServer && <span className="small dim">{noServerWhy}</span>}
          </div>
        </div>

        <div className={`addon${app.hasCache ? ' addon--wide' : ''}`}>
          <div className="addon__text">
            <span className="addon__name">
              Redis {app.hasCache && <Chip tone="ok">Attached</Chip>}
            </span>
            <span className="addon__desc">
              {app.hasCache ? (
                <>
                  Reachable only from {app.name} as <code>REDIS_URL</code> (<code>redis://localhost:6379</code>). It lives inside the app's own task, so
                  there is nothing to browse from outside; flushing it restarts the app.
                </>
              ) : (
                <>
                  A cache next to the app inside its own task, as <code>REDIS_URL</code>. Up to 200 MB; contents disappear on every redeploy.
                </>
              )}
            </span>
            {app.hasCache && (
              <div className="addon__facts">
                <div>
                  <span className="addon__fact-l">Limit</span>
                  <span className="addon__fact-v">200 MB</span>
                </div>
                <div>
                  <span className="addon__fact-l">Running since</span>
                  <span className="addon__fact-v" title={dateTime(app.latestDeployment?.finishedAt)}>
                    {app.latestDeployment?.finishedAt ? relativeTime(app.latestDeployment.finishedAt) : 'not yet'}
                  </span>
                </div>
                <div>
                  <span className="addon__fact-l">Persistence</span>
                  <span className="addon__fact-v">None</span>
                </div>
              </div>
            )}
          </div>
          <div className="addon__actions">
            {app.hasCache ? (
              <>
                {onFlushCache && (
                  <ConfirmButton
                    label="Flush (restarts app)"
                    question={`Flush Redis? ${app.name} restarts, about a minute.`}
                    disabled={locked || busy === 'flush' || !app.latestDeployment}
                    onConfirm={() => run('flush', onFlushCache)}
                  />
                )}
                <ConfirmButton label="Remove Redis" variant="danger" question="Remove Redis and redeploy?" disabled={locked || busy === 'cache'} onConfirm={() => run('cache', () => onCache(false))} />
              </>
            ) : (
              <>
                <Button size="sm" loading={busy === 'cache'} disabled={locked || busy === 'cache' || noRedis} title={noRedis ? noRedisWhy : undefined} onClick={() => void run('cache', () => onCache(true))}>
                  Add Redis
                </Button>
                {noRedis && <span className="small dim">{noRedisWhy}</span>}
              </>
            )}
          </div>
        </div>

        <div className="addon">
          <div className="addon__text">
            <span className="addon__name">
              Storage {app.hasStorage && <Chip tone="ok">Attached</Chip>}
            </span>
            <span className="addon__desc">
              {app.hasStorage ? (
                <>
                  A private S3 bucket, <code>{app.storageBucket}</code>, as <code>S3_BUCKET</code> and <code>S3_REGION</code>. No keys to
                  manage; the app's own role can reach this bucket and nothing else.
                  {app.storageRetentionDays === 0 && ' Kept forever, even if the app is deleted.'}
                </>
              ) : (
                <>
                  A private S3 bucket for uploads and files, as <code>S3_BUCKET</code>. Pick how long objects live.
                </>
              )}
            </span>
          </div>
          <div className="addon__actions">
            <Select value={days} onChange={(e) => setDays(Number(e.target.value))} disabled={locked || busy === 'storage'} style={{ width: 150 }} aria-label="Retention">
              {RETENTION.map((r) => (
                <option key={r.days} value={r.days}>
                  {r.label}
                </option>
              ))}
            </Select>
            {app.hasStorage ? (
              <>
                {retentionChanged && (
                  <Button size="sm" variant="primary" loading={busy === 'storage'} onClick={() => void run('storage', () => onStorage(true, days))}>
                    Save retention
                  </Button>
                )}
                <ConfirmButton
                  label="Remove storage"
                  variant="danger"
                  question={app.storageRetentionDays === 0 ? 'Remove storage? The bucket is kept.' : 'Remove storage and delete everything in it?'}
                  disabled={locked || busy === 'storage'}
                  onConfirm={() => run('storage', () => onStorage(false, days))}
                />
              </>
            ) : (
              <Button size="sm" loading={busy === 'storage'} disabled={locked} onClick={() => void run('storage', () => onStorage(true, days))}>
                Add storage
              </Button>
            )}
          </div>
        </div>
      </div>
    </SettingsCard>
  )
}

// ---------- Danger ----------

export function DangerSection({ app, onDelete }: { app: App; onDelete: () => Promise<void> }) {
  const [confirm, setConfirm] = useState('')
  const [deleting, setDeleting] = useState(false)
  return (
    <SettingsCard
      id="danger"
      title="Delete this app"
      description="Removes the running app, its address, its variables, and its database if it has one. This can't be undone. The repository on GitHub is not touched."
      tone="danger"
      actions={
        <Button
          variant="danger"
          size="sm"
          disabled={confirm !== app.name || app.status === 'deleting'}
          loading={deleting}
          onClick={async () => {
            setDeleting(true)
            try {
              await onDelete()
            } finally {
              setDeleting(false)
            }
          }}
        >
          Delete app
        </Button>
      }
    >
      <Field label={`Type ${app.name} to confirm`} htmlFor="d-confirm">
        <Input id="d-confirm" mono value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" spellCheck={false} />
      </Field>
    </SettingsCard>
  )
}
