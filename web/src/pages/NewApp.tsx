import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, ApiError } from '../api/client'
import type { Builder, Cpu, Plan, Repo, Replicas } from '../api/types'
import { Field, Switch } from '../components/Field'
import { ErrorNote, Loading } from '../components/Notice'
import { useSession } from '../components/Session'
import { useToast } from '../components/Toast'
import { nameProblem, slugify } from '../lib/slug'
import { relativeTime } from '../lib/time'
import { usePoll } from '../lib/usePoll'

const builders: { value: Builder; label: string; hint: string }[] = [
  { value: 'buildpacks', label: 'Auto-detect (buildpacks)', hint: 'For apps that run a server: Next.js, Node, Python, Go.' },
  { value: 'static', label: 'Static site', hint: 'Build once, serve the output folder. Vite, Create React App, plain HTML.' },
  { value: 'dockerfile', label: 'Dockerfile', hint: 'Use the Dockerfile in the repo exactly as written.' },
]

export function NewApp() {
  const { meta } = useSession()
  const [repo, setRepo] = useState<Repo | null>(null)

  return (
    <div className="page page--narrow">
      <div className="page-head">
        <div>
          <div className="eyebrow">New app</div>
          <h1>{repo ? 'Review and create' : 'Pick a repository'}</h1>
        </div>
      </div>
      <div className="steps" aria-label="Progress">
        <div className={`step ${repo ? 'is-done' : 'is-active'}`}>
          <span className="step__n">1</span> Repository
        </div>
        <div className={`step ${repo ? 'is-active' : ''}`}>
          <span className="step__n">2</span> Settings
        </div>
      </div>
      {!meta.githubAppConfigured ? (
        <GitHubNotReady installUrl={meta.githubInstallUrl} org={meta.githubOrg} />
      ) : repo ? (
        <ReviewStep repo={repo} onBack={() => setRepo(null)} />
      ) : (
        <PickRepo onPick={setRepo} installUrl={meta.githubInstallUrl} org={meta.githubOrg} />
      )}
    </div>
  )
}

function GitHubNotReady({ installUrl, org }: { installUrl: string; org: string }) {
  return (
    <div className="card">
      <div className="card__body stack">
        <h2>GitHub isn't connected yet</h2>
        <p className="muted">
          Runway reads repositories through a GitHub App installed on the <b>{org || 'company'}</b> organization. An admin
          needs to finish that setup before anyone can create an app.
        </p>
        {installUrl && (
          <a className="btn btn--primary" href={installUrl} target="_blank" rel="noreferrer">
            Open the GitHub App setup
          </a>
        )}
      </div>
    </div>
  )
}

function PickRepo({ onPick, installUrl, org }: { onPick: (r: Repo) => void; installUrl: string; org: string }) {
  const { data, error, loading, reload } = usePoll(api.repos)
  const [query, setQuery] = useState('')

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return (data ?? []).filter((r) => !q || r.fullName.toLowerCase().includes(q))
  }, [data, query])

  return (
    <div className="stack">
      <p className="muted">
        Pushes to the default branch deploy automatically. Anything private stays private; only people signed in here can
        see it.
      </p>
      <input
        className="input input--mono"
        placeholder="Search repositories"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        autoFocus
        aria-label="Search repositories"
      />
      {error && (
        <ErrorNote>
          {error}{' '}
          <button className="btn btn--sm btn--ghost" onClick={() => void reload()}>
            Retry
          </button>
        </ErrorNote>
      )}
      {loading && !data && <Loading>Listing repositories</Loading>}
      {data && data.length === 0 && (
        <div className="notice notice--accent stack">
          <b>No repositories yet.</b>
          <span>
            The GitHub App can't see any repositories in <b>{org}</b>. Grant it access to the repository you want to deploy,
            then come back.
          </span>
          {installUrl && (
            <a className="btn btn--sm" href={installUrl} target="_blank" rel="noreferrer">
              Manage repository access
            </a>
          )}
        </div>
      )}
      {data && data.length > 0 && (
        <div className="repo-list">
          {filtered.length === 0 && <div className="repo dim">No repositories match “{query}”.</div>}
          {filtered.map((r) => (
            <button
              key={r.id}
              type="button"
              className="repo"
              disabled={!!r.appName || !r.allowed}
              title={!r.allowed ? 'Not on the allowlist. An admin can add it under Admin → Deployable repositories.' : undefined}
              onClick={() => onPick(r)}
            >
              <span className="grow">
                <span className="repo__name">{r.fullName}</span>
                <span className="repo__meta" style={{ display: 'block' }}>
                  {r.private ? 'Private' : 'Public'} · {r.defaultBranch} · pushed {relativeTime(r.pushedAt)}
                </span>
              </span>
              {r.appName ? (
                <span className="small dim">
                  already deployed as <span className="mono">{r.appName}</span>
                </span>
              ) : !r.allowed ? (
                <span className="small dim">not on the allowlist</span>
              ) : (
                <span className="small muted">Select →</span>
              )}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function ReviewStep({ repo, onBack }: { repo: Repo; onBack: () => void }) {
  const { meta } = useSession()
  const toast = useToast()
  const navigate = useNavigate()

  const [rootDir, setRootDir] = useState('')
  const [plan, setPlan] = useState<Plan | null>(null)
  const [planError, setPlanError] = useState<string | null>(null)
  const [planLoading, setPlanLoading] = useState(true)

  const [name, setName] = useState(slugify(repo.name))
  const [builder, setBuilder] = useState<Builder>('buildpacks')
  const [buildCommand, setBuildCommand] = useState('')
  const [startCommand, setStartCommand] = useState('')
  const [outputDir, setOutputDir] = useState('')
  const [port, setPort] = useState(8080)
  const [healthPath, setHealthPath] = useState('/')
  const [cpu, setCpu] = useState<Cpu>(256)
  const [memoryMb, setMemoryMb] = useState(512)
  const [replicas, setReplicas] = useState<Replicas>(1)
  const [wantDatabase, setWantDatabase] = useState(false)
  const [requireAuth, setRequireAuth] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)

  // Re-run detection whenever the root dir settles.
  useEffect(() => {
    let cancelled = false
    setPlanLoading(true)
    setPlanError(null)
    const t = window.setTimeout(async () => {
      try {
        const p = await api.plan(repo.id, rootDir || undefined)
        if (cancelled) return
        setPlan(p)
        setBuilder(p.builder)
        setBuildCommand(p.buildCommand)
        setStartCommand(p.startCommand)
        setOutputDir(p.outputDir)
        setPort(p.port || 8080)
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
  }, [repo.id, rootDir])

  const nameErr = nameProblem(name)
  const canSubmit = !nameErr && !submitting && !planLoading

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!canSubmit) return
    setSubmitting(true)
    setSubmitError(null)
    try {
      const app = await api.createApp({
        name,
        repoId: repo.id,
        rootDir: rootDir || undefined,
        builder,
        buildCommand: buildCommand || undefined,
        startCommand: startCommand || undefined,
        outputDir: outputDir || undefined,
        port,
        healthPath: healthPath || undefined,
        cpu,
        memoryMb,
        replicas,
        wantDatabase,
        requireAuth,
      })
      toast.notify(`Created ${app.name}. First deployment is on its way.`)
      navigate(`/apps/${app.name}`)
    } catch (err) {
      setSubmitError(err instanceof ApiError ? err.message : 'Could not create the app.')
      setSubmitting(false)
    }
  }

  return (
    <form className="stack" onSubmit={submit}>
      <div className="card">
        <div className="card__head">
          <span className="mono">{repo.fullName}</span>
          <button type="button" className="btn btn--ghost btn--sm" onClick={onBack}>
            Change repository
          </button>
        </div>
        <div className="card__body stack" style={{ gap: 18 }}>
          <Field
            label="App name"
            htmlFor="name"
            error={name ? nameErr : null}
            hint={
              <span className="url-preview">
                https://{name || 'your-app'}.{meta.baseDomain}
              </span>
            }
          >
            <input
              id="name"
              className={`input input--mono${name && nameErr ? ' input--invalid' : ''}`}
              value={name}
              onChange={(e) => setName(slugify(e.target.value))}
              autoComplete="off"
              spellCheck={false}
            />
          </Field>

          {planLoading ? (
            <Loading>Inspecting {repo.defaultBranch}</Loading>
          ) : planError ? (
            <ErrorNote>{planError} You can still fill in the settings by hand.</ErrorNote>
          ) : plan ? (
            <div className="plan-notes">
              <span>
                Detected <b>{plan.framework}</b> at <span className="mono">{plan.headSha.slice(0, 7)}</span>
                {plan.headMessage ? ` — ${plan.headMessage}` : ''}
              </span>
              {plan.notes.length > 0 && (
                <ul style={{ margin: 0, padding: 0 }}>
                  {plan.notes.map((n, i) => (
                    <li key={i}>{n}</li>
                  ))}
                </ul>
              )}
            </div>
          ) : null}

          <Field label="How to build it" htmlFor="builder" hint={builders.find((b) => b.value === builder)?.hint}>
            <select id="builder" className="select" value={builder} onChange={(e) => setBuilder(e.target.value as Builder)}>
              {builders.map((b) => (
                <option key={b.value} value={b.value}>
                  {b.label}
                </option>
              ))}
            </select>
          </Field>

          {builder !== 'dockerfile' && (
            <div className="grid-2">
              <Field label="Build command" htmlFor="build" hint="Runs once during the build. Leave empty if there's nothing to build.">
                <input
                  id="build"
                  className="input input--mono"
                  value={buildCommand}
                  onChange={(e) => setBuildCommand(e.target.value)}
                  placeholder="npm run build"
                />
              </Field>
              {builder === 'static' ? (
                <Field label="Output folder" htmlFor="out" hint="Where the built site ends up.">
                  <input
                    id="out"
                    className="input input--mono"
                    value={outputDir}
                    onChange={(e) => setOutputDir(e.target.value)}
                    placeholder="dist"
                  />
                </Field>
              ) : (
                <Field label="Start command" htmlFor="start" hint="Must listen on the port below.">
                  <input
                    id="start"
                    className="input input--mono"
                    value={startCommand}
                    onChange={(e) => setStartCommand(e.target.value)}
                    placeholder="npm start"
                  />
                </Field>
              )}
            </div>
          )}

          <div className="grid-3">
            <Field label="Root folder" htmlFor="rootDir" hint="For monorepos. Empty means the repo root.">
              <input
                id="rootDir"
                className="input input--mono"
                value={rootDir}
                onChange={(e) => setRootDir(e.target.value.replace(/^\/+/, ''))}
                placeholder="apps/site"
              />
            </Field>
            <Field label="Port" htmlFor="port" hint={builder === 'dockerfile' ? 'What the container listens on.' : 'Always 8080 for buildpacks.'}>
              <input
                id="port"
                className="input input--mono"
                type="number"
                min={1024}
                max={65535}
                value={port}
                disabled={builder !== 'dockerfile'}
                onChange={(e) => setPort(Number(e.target.value))}
              />
            </Field>
            <Field label="Health check path" htmlFor="health" hint="Must answer 200 once the app is up.">
              <input id="health" className="input input--mono" value={healthPath} onChange={(e) => setHealthPath(e.target.value)} />
            </Field>
          </div>

          <Switch
            checked={wantDatabase}
            onChange={setWantDatabase}
            label="Add a Postgres database"
            hint="A private database just for this app. The connection string is handed to it as DATABASE_URL."
          />

          <Switch
            checked={requireAuth && meta.authGating}
            onChange={setRequireAuth}
            label="Require sign-in"
            hint={
              meta.authGating
                ? `Visitors must sign in with a ${meta.githubOrg === 'fufild' ? 'fufild.com' : 'company'} Google account before they see the app. The app receives the signed-in user's email in a header.`
                : 'Not available yet: an admin needs to finish the sign-in setup.'
            }
          />

          <details className="advanced">
            <summary>Size and scale</summary>
            <div className="grid-3">
              <Field label="CPU" htmlFor="cpu">
                <select id="cpu" className="select" value={cpu} onChange={(e) => setCpu(Number(e.target.value) as Cpu)}>
                  <option value={256}>¼ vCPU</option>
                  <option value={512}>½ vCPU</option>
                  <option value={1024}>1 vCPU</option>
                </select>
              </Field>
              <Field label="Memory" htmlFor="mem">
                <select id="mem" className="select" value={memoryMb} onChange={(e) => setMemoryMb(Number(e.target.value))}>
                  <option value={512}>512 MB</option>
                  <option value={1024}>1 GB</option>
                  <option value={2048}>2 GB</option>
                </select>
              </Field>
              <Field label="Instances" htmlFor="rep" hint="Two for zero-downtime restarts.">
                <select id="rep" className="select" value={replicas} onChange={(e) => setReplicas(Number(e.target.value) as Replicas)}>
                  <option value={1}>1</option>
                  <option value={2}>2</option>
                </select>
              </Field>
            </div>
          </details>
        </div>
      </div>

      {submitError && <ErrorNote>{submitError}</ErrorNote>}

      <div className="row row--between">
        <span className="small dim">Deploys start right away and take a few minutes the first time.</span>
        <button type="submit" className="btn btn--accent btn--lg" disabled={!canSubmit}>
          {submitting ? 'Creating…' : 'Create and deploy'}
        </button>
      </div>
    </form>
  )
}
