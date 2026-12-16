import { useEffect, useMemo, useState } from 'react'
import { Navigate, useNavigate } from 'react-router-dom'
import { api, ApiError } from '../api/client'
import { CappedNotice } from '../components/billing/BillingNotice'
import { billingRefusalText } from '../lib/billing'
import { TierControl } from '../components/settings/TierControl'
import { useOnboarding } from '../lib/onboarding'
import type { Billing, Builder, Cpu, Meta, Plan, Repo, Replicas, RepoConfig, Runtime, StaticMode, Tier } from '../api/types'
import { runtimeHint, runtimeLabel } from '../lib/runtime'
import { RuntimePicker } from '../ui/RuntimePicker/RuntimePicker'
import { builderOptions } from '../components/settings/Sections'
import { limitLabel } from './app/Jobs'
import { describeSchedule, ScheduleBuilder } from '../ui/ScheduleBuilder/ScheduleBuilder'
import { useSession } from '../components/Session'
import { useFlag } from '../lib/features'
import { useProduct } from '../lib/product'
import { nameProblem, slugify } from '../lib/slug'
import { relativeTime } from '../lib/time'
import { usePoll } from '../lib/usePoll'
import { withSpan } from '../lib/telemetry'
import { Button } from '../ui/Button/Button'
import { Card, CardBody, CardFooter, CardHeader } from '../ui/Card/Card'
import { Chip } from '../ui/Chip/Chip'
import { ErrorNote, Loading, Notice } from '../ui/Feedback/Feedback'
import { SkeletonTable } from '../ui/Skeleton/Skeleton'
import { BranchLink, CommitLink, RepoLink } from '../ui/GitHubLink/GitHubLink'
import { Field } from '../ui/Form/Field'
import { Input, Select } from '../ui/Form/Input'
import { Switch } from '../ui/Form/Switch'
import { Steps } from '../ui/Steps/Steps'
import { KeyValue } from '../ui/Table/Table'
import { useToast } from '../ui/Toast/Toast'
import './NewApp.css'

export type NewAppConfig = {
  name: string
  rootDir: string
  builder: Builder
  buildCommand: string
  startCommand: string
  outputDir: string
  port: number
  healthPath: string
  cpu: Cpu
  memoryMb: number
  replicas: Replicas
  /** Spot capacity (standard) or on-demand (reliable). */
  tier: Tier
  wantDatabase: boolean
  requireAuth: boolean
  /** A website that is always on, or a job whose command runs on a schedule and exits. */
  kind: 'web' | 'job'
  /** How it runs (docs/adr/0001): static files, functions, or a container. Detected; the person can change it. */
  runtime: Runtime
  staticMode: StaticMode
  schedule: string
  timeoutMinutes: number
  /** From the repo's config file only; the wizard has no controls for these yet. */
  wantCache: boolean
  wantStorage: boolean
  storageRetentionDays: number
  jobs: { name: string; schedule: string; command: string; timeoutMinutes?: number }[]
}

export function defaultConfig(repo: Repo): NewAppConfig {
  return {
    name: slugify(repo.name),
    rootDir: '',
    builder: 'buildpacks',
    buildCommand: '',
    startCommand: '',
    outputDir: '',
    port: 8080,
    healthPath: '/',
    cpu: 256,
    memoryMb: 512,
    replicas: 1,
    tier: 'standard',
    wantDatabase: false,
    requireAuth: true,
    kind: 'web',
    runtime: 'container',
    staticMode: '',
    schedule: '0 9 * * *',
    timeoutMinutes: 60,
    wantCache: false,
    wantStorage: false,
    storageRetentionDays: 90,
    jobs: [],
  }
}

/** Lays a repo's config file over the wizard's defaults. Anything the file does not mention is left alone. */
export function applyRepoConfig(c: NewAppConfig, r: RepoConfig | null): NewAppConfig {
  if (!r) return c
  return {
    ...c,
    kind: r.kind ?? c.kind,
    runtime: r.runtime ?? c.runtime,
    healthPath: r.healthPath ?? c.healthPath,
    cpu: r.cpu ?? c.cpu,
    memoryMb: r.memoryMb ?? c.memoryMb,
    replicas: r.replicas ?? c.replicas,
    requireAuth: r.requireSignIn ?? c.requireAuth,
    wantDatabase: r.database ?? c.wantDatabase,
    wantCache: r.redis ?? c.wantCache,
    wantStorage: r.storage ?? c.wantStorage,
    storageRetentionDays: r.storageRetentionDays ?? c.storageRetentionDays,
    schedule: r.schedule ?? c.schedule,
    timeoutMinutes: r.timeoutMinutes ?? c.timeoutMinutes,
    jobs: r.jobs ?? c.jobs,
  }
}

const STEPS = ['Repository', 'Configure', 'Confirm']

export function NewApp() {
  const product = useProduct()
  const { meta, me } = useSession()
  const toast = useToast()
  const navigate = useNavigate()
  const [repo, setRepo] = useState<Repo | null>(null)
  const [config, setConfig] = useState<NewAppConfig | null>(null)
  const [plan, setPlan] = useState<Plan | null>(null)
  const [step, setStep] = useState(0)
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)
  const ob = useOnboarding(me.workspace.id)

  async function create() {
    if (!repo || !config) return
    setSubmitting(true)
    setSubmitError(null)
    try {
      const app = await withSpan('create app', { 'app.name': config.name, 'app.kind': config.kind }, () =>
        api.createApp({
          name: config.name,
          repoId: repo.id,
          rootDir: config.rootDir || undefined,
          builder: config.builder,
          buildCommand: config.buildCommand || undefined,
          startCommand: config.startCommand || undefined,
          outputDir: config.outputDir || undefined,
          port: config.port,
          healthPath: config.healthPath || undefined,
          cpu: config.cpu,
          memoryMb: config.memoryMb,
          replicas: config.replicas,
          tier: config.tier,
          wantDatabase: config.wantDatabase,
          requireAuth: config.kind === 'web' && config.requireAuth && meta.authGating,
          kind: config.kind,
          runtime: config.kind === 'job' ? 'container' : config.runtime,
          staticMode: config.runtime === 'static' ? config.staticMode || undefined : undefined,
          detectedRuntime: plan?.runtime,
          runtimeReason: plan?.runtimeReason,
          ...(config.kind === 'job' ? { schedule: config.schedule, timeoutMinutes: config.timeoutMinutes } : {}),
          wantCache: config.wantCache,
          wantStorage: config.wantStorage,
          storageRetentionDays: config.storageRetentionDays,
          jobs: config.kind === 'web' && config.jobs.length ? config.jobs : undefined,
        }),
      )
      toast.notify(`Created ${app.name}. First deployment is on its way.`)
      navigate(`/apps/${app.name}/deployments`)
    } catch (err) {
      const reason = err instanceof ApiError ? err.billingReason : null
      // The API's own words, including the 403 when the repository is not in an installation this workspace can use.
      setSubmitError(reason ? billingRefusalText(reason) : err instanceof ApiError ? err.message : 'Could not create the app.')
      setSubmitting(false)
    }
  }

  // Nothing to deploy from, or nothing to pay with: the welcome flow explains what to do.
  if (!ob.loading && !ob.error && ob.unmet) return <Navigate to="/welcome" replace />

  return (
    <div className="page page--narrow">
      <div className="page-head">
        <div>
          <h1>{step === 0 ? 'Pick a repository' : step === 1 ? 'Configure' : 'Confirm and create'}</h1>
          <p className="small">
            {step === 0
              ? 'Pushes to the default branch deploy automatically.'
              : step === 1
                ? `${product.name} inspected the repository and filled this in. Change what you need.`
                : 'Check the read-back. Nothing exists until you press Create.'}
          </p>
        </div>
      </div>
      <div className="newapp__steps">
        <Steps steps={STEPS} current={step} />
      </div>
      {ob.billing && <CappedNotice billing={ob.billing} />}

      {!meta.githubAppConfigured ? (
        <GitHubNotReady installUrl={meta.githubInstallUrl} appSlug={meta.githubAppSlug} />
      ) : step === 0 ? (
        <PickRepo
          installUrl={meta.githubInstallUrl}
          onPick={(r) => {
            if (r.id !== repo?.id) {
              setConfig(defaultConfig(r))
              setPlan(null)
            }
            setRepo(r)
            setStep(1)
          }}
        />
      ) : step === 1 && repo && config ? (
        <Configure
          repo={repo}
          meta={meta}
          workspaceAdmin={me.workspace.role !== 'member'}
          config={config}
          plan={plan}
          onPlan={setPlan}
          onChange={setConfig}
          detect={(rootDir) => api.plan(repo.id, rootDir || undefined)}
          onBack={() => setStep(0)}
          onNext={() => setStep(2)}
        />
      ) : repo && config ? (
        <Confirm
          repo={repo}
          meta={meta}
          config={config}
          plan={plan}
          submitting={submitting}
          error={submitError}
          billing={ob.billing}
          onBack={() => setStep(1)}
          onCreate={() => void create()}
          onChange={setConfig}
        />
      ) : null}
    </div>
  )
}

function GitHubNotReady({ installUrl, appSlug }: { installUrl: string; appSlug: string }) {
  const { name } = useProduct()
  return (
    <Card>
      <CardBody className="stack">
        <h2>GitHub isn't connected yet</h2>
        <p className="muted">
          {name} reads repositories through its GitHub App{appSlug ? <> (<span className="mono">{appSlug}</span>)</> : ''}. Install it on the
          organization or account that holds your repositories before anyone can create an app.
        </p>
        {installUrl && (
          <div>
            <Button variant="primary" href={installUrl} target="_blank" rel="noreferrer">
              Open the GitHub App setup
            </Button>
          </div>
        )}
      </CardBody>
    </Card>
  )
}

// ---------- step 1: repository ----------

function PickRepo({ onPick, installUrl }: { onPick: (r: Repo) => void; installUrl: string }) {
  const { data, error, loading, reload } = usePoll(api.repos)
  // The workspace's own installation link, so "no repositories" points at the
  // installation this workspace deploys through rather than a generic setup URL.
  const github = usePoll(api.workspaceGithub)
  const manageUrl = github.data?.installUrl || installUrl
  const [query, setQuery] = useState('')
  return (
    <div className="stack">
      <Input
        mono
        placeholder="Search repositories"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        autoFocus
        aria-label="Search repositories"
      />
      {error && (
        <ErrorNote
          actions={
            <Button size="sm" onClick={() => void reload()}>
              Retry
            </Button>
          }
        >
          {error}
        </ErrorNote>
      )}
      {loading && !data && <SkeletonTable rows={5} cols={2} />}
      {data && data.length === 0 && <NoRepos installUrl={manageUrl} />}
      {data && data.length > 0 && <RepoList repos={data} query={query} onPick={onPick} />}
    </div>
  )
}

/**
 * The workspace's GitHub App installation reaches no repositories yet: the fix
 * is on GitHub, so send them there.
 */
export function NoRepos({ installUrl }: { installUrl: string }) {
  return (
    <Notice
      tone="accent"
      actions={
        installUrl ? (
          <Button size="sm" href={installUrl} target="_blank" rel="noreferrer">
            Manage repository access
          </Button>
        ) : undefined
      }
    >
      <b>No repositories yet.</b> This workspace's GitHub App installation cannot see any repositories yet. Choose repositories on
      GitHub, then come back.
    </Notice>
  )
}

/** The pickable list. Already-deployed repos are shown but disabled; everything else can be selected. */
export function RepoList({ repos, query, onPick }: { repos: Repo[]; query: string; onPick: (r: Repo) => void }) {
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return repos.filter((r) => !q || r.fullName.toLowerCase().includes(q))
  }, [repos, query])
  return (
    <div className="repolist" role="list">
      {filtered.length === 0 && <div className="repo repo--empty dim">No repositories match “{query}”.</div>}
      {filtered.map((r) => (
        <button key={r.id} type="button" role="listitem" className="repo" disabled={!!r.appName} onClick={() => onPick(r)}>
          <span className="repo__text">
            <span className="repo__name">{r.fullName}</span>
            <span className="repo__meta">
              {r.private ? 'Private' : 'Public'} · {r.defaultBranch} · pushed {relativeTime(r.pushedAt)}
            </span>
          </span>
          <span className="repo__side">
            {r.appName ? (
              <span className="small dim">
                deployed as <span className="mono">{r.appName}</span>
              </span>
            ) : (
              <span className="small repo__go">Select →</span>
            )}
          </span>
        </button>
      ))}
    </div>
  )
}

// ---------- step 2: configure ----------

export function Configure({
  repo,
  meta,
  workspaceAdmin,
  config,
  plan,
  onPlan,
  onChange,
  detect,
  onBack,
  onNext,
}: {
  repo: Repo
  meta: Meta
  /** Workspace owners and admins may create a public app; everyone else gets sign-in on. */
  workspaceAdmin: boolean
  config: NewAppConfig
  plan: Plan | null
  onPlan: (p: Plan | null) => void
  onChange: (c: NewAppConfig) => void
  detect: (rootDir: string) => Promise<Plan>
  onBack: () => void
  onNext: () => void
}) {
  const product = useProduct()
  // Flags only decide what is drawn: the config keeps every field either way.
  const signInFlag = useFlag('app-sign-in-gating')
  const jobsFlag = useFlag('scheduled-jobs')
  const [planError, setPlanError] = useState<string | null>(null)
  const [planLoading, setPlanLoading] = useState(!plan)
  const set = <K extends keyof NewAppConfig>(k: K, v: NewAppConfig[K]) => onChange({ ...config, [k]: v })
  // Sign-in is on for every app; only an admin can create a public one. If
  // the repo's config file asked for public, a member is told why it stays on.
  const fileWantsPublic = plan?.config?.requireSignIn === false

  // Run detection on entry and whenever the root folder settles; the plan fills the build fields.
  const rootDir = config.rootDir
  useEffect(() => {
    let cancelled = false
    setPlanLoading(true)
    setPlanError(null)
    const t = window.setTimeout(async () => {
      try {
        const p = await detect(rootDir)
        if (cancelled) return
        onPlan(p)
        onChange(applyRepoConfig({ ...config, builder: p.builder, buildCommand: p.buildCommand, startCommand: p.startCommand, outputDir: p.outputDir, port: p.port || 8080, runtime: p.runtime, staticMode: p.staticMode }, p.config))
      } catch (e) {
        if (!cancelled) setPlanError(e instanceof ApiError ? e.message : 'Could not inspect the repository.')
      } finally {
        if (!cancelled) setPlanLoading(false)
      }
    }, 250)
    return () => {
      cancelled = true
      window.clearTimeout(t)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [repo.id, rootDir])

  const nameErr = nameProblem(config.name)
  const hint = builderOptions.find((b) => b.value === config.builder)?.hint

  return (
    <form
      className="stack stack--lg"
      onSubmit={(e) => {
        e.preventDefault()
        if (!nameErr && !planLoading) onNext()
      }}
    >
      <Card>
        <CardHeader
          title={<span className="mono">{repo.fullName}</span>}
          description={`${repo.private ? 'Private' : 'Public'} · ${repo.defaultBranch}`}
          actions={
            <Button size="sm" variant="ghost" onClick={onBack}>
              Change repository
            </Button>
          }
        />
        <CardBody className="stack stack--lg">
          <Field label="What is this?" htmlFor="kind-web">
            <div className="newapp__kinds" role="radiogroup" aria-label="Kind of app">
              <button type="button" id="kind-web" role="radio" aria-checked={config.kind === 'web'} className={`newapp__kind${config.kind === 'web' ? ' is-on' : ''}`} onClick={() => set('kind', 'web')}>
                <span className="newapp__kind-name">Website</span>
                <span className="newapp__kind-desc">Always on, gets an address.</span>
              </button>
              {jobsFlag && (
                <button type="button" role="radio" aria-checked={config.kind === 'job'} className={`newapp__kind${config.kind === 'job' ? ' is-on' : ''}`} onClick={() => set('kind', 'job')}>
                  <span className="newapp__kind-name">Scheduled job</span>
                  <span className="newapp__kind-desc">Runs its command on a schedule, then exits. No address.</span>
                </button>
              )}
            </div>
          </Field>

          <Field
            label="App name"
            htmlFor="name"
            error={config.name ? nameErr : null}
            hint={
              config.kind === 'job' ? (
                "Names are unique within your workspace. The job's name in the list and the logs."
              ) : (
                <>
                  Names are unique within your workspace. The address is <span className="mono">https://{config.name || 'your-app'}-xxxx.{meta.baseDomain}</span>, assigned when the app is created.
                </>
              )
            }
          >
            <Input id="name" mono invalid={!!config.name && !!nameErr} value={config.name} onChange={(e) => set('name', slugify(e.target.value))} autoComplete="off" spellCheck={false} />
          </Field>

          {config.kind === 'web' && (

            <Field label="How it runs" htmlFor="runtime-static" hint={plan ? runtimeHint(config.runtime, plan.framework, config.runtime === plan.runtime ? plan.runtimeReason : '') : 'Decided from the repository once it has been inspected.'}>

              <RuntimePicker value={config.runtime} detected={plan?.runtime} choices={plan?.runtimes} disabled={planLoading} onChange={(r) => set('runtime', r)} />

            </Field>

          )}

          {config.kind === 'job' && (
            <div className="stack">
              <Field label="Runs" htmlFor="job-when">
                <ScheduleBuilder id="job-when" value={config.schedule} onChange={(v) => set('schedule', v)} />
              </Field>
              <Field label="Time limit" htmlFor="job-limit" hint="A run past this is stopped.">
                <Select id="job-limit" value={config.timeoutMinutes} onChange={(e) => set('timeoutMinutes', Number(e.target.value))} style={{ maxWidth: 200 }}>
                  {[15, 30, 60, 180, 360].map((l) => (
                    <option key={l} value={l}>
                      {limitLabel(l)}
                    </option>
                  ))}
                </Select>
              </Field>
            </div>
          )}

          {planLoading ? (
            <Loading>Inspecting {repo.defaultBranch}</Loading>
          ) : planError ? (
            <ErrorNote>{planError} You can still fill in the settings by hand.</ErrorNote>
          ) : plan ? (
            <Notice>
              <div className="stack stack--sm">
                <span>
                  Detected <b>{plan.framework}</b> at <CommitLink repo={repo.fullName} sha={plan.headSha} />
                  {plan.headMessage ? <span className="dim"> — {plan.headMessage}</span> : ''}
                </span>
                {plan.notes.length > 0 && (
                  <ul className="small muted">
                    {plan.notes.map((n, i) => (
                      <li key={i}>{n}</li>
                    ))}
                  </ul>
                )}
              </div>
            </Notice>
          ) : null}
          {plan?.config && (
            <Notice tone={plan.config.warnings.length ? 'warn' : 'accent'}>
              <div className="stack stack--sm">
                <span>
                  <b>{product.slug}.json</b> in the repository filled in {plan.config.applied.length ? plan.config.applied.join(', ') : 'nothing'}. Change anything below; the file only sets the starting point.
                </span>
                {plan.config.warnings.length > 0 && (
                  <ul className="small">
                    {plan.config.warnings.map((w, i) => (
                      <li key={i}>Ignored: {w}</li>
                    ))}
                  </ul>
                )}
              </div>
            </Notice>
          )}

          <Field label="How to build it" htmlFor="builder" hint={hint}>
            <Select id="builder" value={config.builder} onChange={(e) => set('builder', e.target.value as Builder)}>
              {builderOptions.map((b) => (
                <option key={b.value} value={b.value}>
                  {b.label}
                </option>
              ))}
            </Select>
          </Field>

          {config.builder !== 'dockerfile' && (
            <div className="grid-2">
              <Field label="Build command" htmlFor="build" hint="Runs once during the build. Leave empty if there's nothing to build.">
                <Input id="build" mono value={config.buildCommand} onChange={(e) => set('buildCommand', e.target.value)} placeholder="npm run build" />
              </Field>
              {config.builder === 'static' ? (
                <Field label="Output folder" htmlFor="out" hint="Where the built site ends up.">
                  <Input id="out" mono value={config.outputDir} onChange={(e) => set('outputDir', e.target.value)} placeholder="dist" />
                </Field>
              ) : (
                <Field label={config.kind === 'job' ? 'Command' : 'Start command'} htmlFor="start" hint={config.kind === 'job' ? 'Runs on the schedule, then exits. Empty runs the image as built.' : 'Must listen on the port below.'}>
                  <Input id="start" mono value={config.startCommand} onChange={(e) => set('startCommand', e.target.value)} placeholder={config.kind === 'job' ? 'python sync.py' : 'npm start'} />
                </Field>
              )}
            </div>
          )}

          <div className="grid-3">
            <Field label="Root folder" htmlFor="rootDir" hint="For monorepos. Empty means the repo root.">
              <Input id="rootDir" mono value={config.rootDir} onChange={(e) => set('rootDir', e.target.value.replace(/^\/+/, ''))} placeholder="apps/site" />
            </Field>
            {config.kind === 'web' && (
              <>
                <Field label="Port" htmlFor="port" hint={config.builder === 'dockerfile' ? 'What the container listens on.' : 'Always 8080 for buildpacks.'}>
                  <Input id="port" mono type="number" min={1024} max={65535} value={config.port} disabled={config.builder !== 'dockerfile'} onChange={(e) => set('port', Number(e.target.value))} />
                </Field>
                <Field label="Health check path" htmlFor="health" hint="Must answer 200 once the app is up.">
                  <Input id="health" mono value={config.healthPath} onChange={(e) => set('healthPath', e.target.value)} />
                </Field>
              </>
            )}
          </div>

          <Switch
            checked={config.wantDatabase}
            onChange={(v) => set('wantDatabase', v)}
            label="Add a Postgres database"
            hint="A private database just for this app, handed to it as DATABASE_URL."
          />

          {config.kind === 'web' && signInFlag && (
            <>
              <Switch
                checked={meta.authGating && (workspaceAdmin ? config.requireAuth : true)}
                disabled={!meta.authGating || !workspaceAdmin}
                onChange={(v) => set('requireAuth', v)}
                label="Require sign-in"
                hint={
                  !meta.authGating
                    ? 'Not available yet: an admin needs to finish the sign-in setup.'
                    : workspaceAdmin
                      ? 'On for every app. Off makes the app reachable by anyone on the internet; only workspace admins can do that, and it is recorded.'
                      : 'On for every app: visitors sign in first, and the app receives their email in a header. An admin can make the app public after it is created.'
                }
              />
              {fileWantsPublic && meta.authGating && !workspaceAdmin && (
                <Notice tone="warn">
                  The repository's <span className="mono">{product.slug}.json</span> asks for a public app. Making an app public is a workspace admin's
                  call, so sign-in stays on; ask a workspace admin once it exists.
                </Notice>
              )}
            </>
          )}

          <details className="newapp__advanced">
            <summary>Size and scale</summary>
            <div className="grid-3">
              <Field label="CPU" htmlFor="cpu">
                <Select id="cpu" value={config.cpu} onChange={(e) => set('cpu', Number(e.target.value) as Cpu)}>
                  <option value={256}>¼ vCPU</option>
                  <option value={512}>½ vCPU</option>
                  <option value={1024}>1 vCPU</option>
                </Select>
              </Field>
              <Field label="Memory" htmlFor="mem">
                <Select id="mem" value={config.memoryMb} onChange={(e) => set('memoryMb', Number(e.target.value))}>
                  <option value={512}>512 MB</option>
                  <option value={1024}>1 GB</option>
                  <option value={2048}>2 GB</option>
                </Select>
              </Field>
              {config.kind === 'web' && (
                <Field label="Instances" htmlFor="rep" hint="Two for zero-downtime restarts.">
                  <Select id="rep" value={config.replicas} onChange={(e) => set('replicas', Number(e.target.value) as Replicas)}>
                    <option value={1}>1</option>
                    <option value={2}>2</option>
                  </Select>
                </Field>
              )}
            </div>
          </details>
        </CardBody>
        <CardFooter note="Nothing is created yet.">
          <Button variant="ghost" onClick={onBack}>
            Back
          </Button>
          <Button type="submit" variant="primary" disabled={!!nameErr || planLoading}>
            Review →
          </Button>
        </CardFooter>
      </Card>
    </form>
  )
}

// ---------- step 3: confirm ----------

const cpuLabel: Record<number, string> = { 256: '¼ vCPU', 512: '½ vCPU', 1024: '1 vCPU' }

export function Confirm({
  repo,
  meta,
  config,
  plan,
  submitting,
  error,
  billing,
  onBack,
  onCreate,
  onChange,
}: {
  repo: Repo
  meta: Meta
  config: NewAppConfig
  plan: Plan | null
  submitting?: boolean
  error?: string | null
  billing?: Billing | null
  onBack: () => void
  onCreate: () => void
  /** The Tier control lives on this step, so it can change the config too. */
  onChange?: (c: NewAppConfig) => void
}) {
  const product = useProduct()
  const signInFlag = useFlag('app-sign-in-gating')
  const tierFlag = useFlag('reliable-tier')
  const builder = builderOptions.find((b) => b.value === config.builder)?.label ?? config.builder
  const noCard = !!billing?.configured && billing.status === 'no_card'
  return (
    <div className="stack stack--lg">
      <Card>
        <CardHeader title="What you'll get" description={`${product.name} creates the container repository, the secret store, and any add-ons, then starts the first deployment.`} />
        <CardBody>
          <KeyValue
            items={[
              { key: 'Repository', value: <RepoLink repo={repo.fullName} /> },
              { key: 'Branch', value: <BranchLink repo={repo.fullName} branch={repo.defaultBranch} /> },
              ...(config.rootDir ? [{ key: 'Root folder', value: <span className="mono">/{config.rootDir}</span> }] : []),
              config.kind === 'job'
                ? { key: 'Runs', value: `${describeSchedule(config.schedule)} · limit ${limitLabel(config.timeoutMinutes)}` }
                : {
                    key: 'Address',
                    value: (
                      <span className="mono">
                        https://{config.name}-xxxx.{meta.baseDomain} <span className="dim">(assigned on create)</span>
                      </span>
                    ),
                  },
              ...(config.kind === 'web' ? [{ key: 'Runs as', value: `${runtimeLabel[config.runtime]}${plan && plan.runtime === config.runtime ? ' · detected' : ''}` }] : []),
              { key: 'Build', value: `${builder}${plan ? ` · ${plan.framework}` : ''}` },
              ...(config.builder !== 'dockerfile' && config.buildCommand ? [{ key: 'Build command', value: <span className="mono">{config.buildCommand}</span> }] : []),
              ...(config.builder === 'buildpacks' && config.startCommand ? [{ key: config.kind === 'job' ? 'Command' : 'Start command', value: <span className="mono">{config.startCommand}</span> }] : []),
              ...(config.builder === 'static' ? [{ key: 'Output folder', value: <span className="mono">{config.outputDir || 'dist'}</span> }] : []),
              ...(config.kind === 'web' ? [{ key: 'Port · health', value: <span className="mono">{config.port} · {config.healthPath || '/'}</span> }] : []),
              { key: 'Size', value: `${cpuLabel[config.cpu] ?? config.cpu} · ${config.memoryMb >= 1024 ? `${config.memoryMb / 1024} GB` : `${config.memoryMb} MB`}${config.kind === 'web' ? ` · ${config.replicas} instance${config.replicas === 1 ? '' : 's'}` : ' per run'}` },
              ...(tierFlag ? [{ key: 'Tier', value: <TierControl value={config.tier} runtime={config.kind === 'job' ? 'container' : config.runtime} onChange={(tier) => onChange?.({ ...config, tier })} /> }] : []),
              {
                key: 'Add-ons',
                value:
                  config.wantDatabase || config.wantCache || config.wantStorage || config.jobs.length > 0 || (config.kind === 'web' && meta.authGating && signInFlag) ? (
                    <span className="row row--wrap" style={{ gap: 6 }}>
                      {config.wantDatabase && <Chip tone="ok">Postgres</Chip>}
                      {config.wantCache && <Chip tone="ok">Redis</Chip>}
                      {config.wantStorage && <Chip tone="ok">Storage · {config.storageRetentionDays === 0 ? 'kept forever' : `${config.storageRetentionDays} days`}</Chip>}
                      {config.kind === 'web' && config.jobs.map((j) => <Chip key={j.name} mono>{j.name}</Chip>)}
                      {config.kind === 'web' && meta.authGating && signInFlag && (config.requireAuth ? <Chip tone="accent">Sign-in required</Chip> : <Chip tone="warn">Public · no sign-in</Chip>)}
                    </span>
                  ) : (
                    <span className="dim">None. You can add Postgres, Redis or storage later.</span>
                  ),
              },
              ...(plan ? [{ key: 'First deployment', value: <span>
                <CommitLink repo={repo.fullName} sha={plan.headSha} /> {plan.headMessage && <span className="dim">— {plan.headMessage}</span>}
              </span> }] : []),
            ]}
          />
        </CardBody>
        <CardFooter note="Deploys start right away and take a few minutes the first time.">
          <Button variant="ghost" onClick={onBack} disabled={submitting}>
            Back
          </Button>
          {noCard ? (
            <Button variant="primary" size="lg" to="/welcome">
              Add a payment method first
            </Button>
          ) : (
            <Button variant="primary" size="lg" onClick={onCreate} loading={submitting}>
              Create and deploy
            </Button>
          )}
        </CardFooter>
      </Card>
      {error && <ErrorNote>{error}</ErrorNote>}
    </div>
  )
}
