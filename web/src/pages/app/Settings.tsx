import { useEffect } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, failure } from '../../api/client'
import type { UpdateApp } from '../../api/types'
import { DomainsSection } from '../../components/settings/DomainsSection'
import { AddOnsSection, BuildSection, DangerSection, GeneralSection, NotificationsSection, SignInSection, SizeSection, VariablesSection } from '../../components/settings/Sections'
import { useSession } from '../../components/Session'
import { useFlag } from '../../lib/features'
import { useProduct } from '../../lib/product'
import { usePoll } from '../../lib/usePoll'
import { SideIndex } from '../../ui/SideIndex/SideIndex'
import { Notice } from '../../ui/Feedback/Feedback'
import { useToast } from '../../ui/Toast/Toast'
import { useApp } from '../AppDetail'
import '../../components/settings/Settings.css'

const indexAll = [
  { id: 'general', label: 'General' },
  { id: 'domains', label: 'Domains' },
  { id: 'build', label: 'Build and run' },
  { id: 'signin', label: 'Sign-in' },
  { id: 'size', label: 'Size and scale' },
  { id: 'variables', label: 'Variables' },
  { id: 'addons', label: 'Add-ons' },
  { id: 'notifications', label: 'Notifications' },
  { id: 'danger', label: 'Delete', tone: 'danger' as const },
]

export function Settings() {
  const product = useProduct()
  const { app, reloadApp } = useApp()
  const isJob = app.kind === 'job'
  const signInFlag = useFlag('app-sign-in-gating')
  const domainsFlag = useFlag('custom-domains')
  const showSignIn = !isJob && signInFlag
  const showDomains = !isJob && domainsFlag
  const index = indexAll.filter((i) => (i.id === 'signin' ? showSignIn : i.id === 'domains' ? showDomains : true))
  const { me, meta } = useSession()
  const toast = useToast()
  const navigate = useNavigate()
  const { hash } = useLocation()
  const env = usePoll(() => api.env(app.name), { deps: [app.name] })
  const notif = usePoll(api.workspaceNotifications, { deps: [] })
  const domains = usePoll(() => (isJob ? Promise.resolve([]) : api.domains(app.name)), { deps: [app.name, isJob], intervalMs: 20_000, active: true })

  // Arriving with #variables (from the Overview, or an old bookmark) scrolls there once the sections exist.
  useEffect(() => {
    if (!hash) return
    const el = document.getElementById(hash.slice(1))
    if (el) el.scrollIntoView({ block: 'start' })
  }, [hash])

  const fail = (e: unknown, fallback: string) => toast.fail(failure(e, fallback))

  async function save(patch: UpdateApp) {
    try {
      const before = app.latestDeployment?.number ?? 0
      const updated = await api.updateApp(app.name, patch)
      await reloadApp()
      if ((updated.latestDeployment?.number ?? 0) > before) {
        toast.notify(`Saved. Redeploying ${app.name} now so sign-in is ${updated.requireAuth ? 'required' : 'no longer required'}.`)
        navigate(`/apps/${app.name}/deployments`)
      } else {
        toast.notify('Saved. It applies on the next deployment.')
      }
    } catch (e) {
      fail(e, 'Could not save settings.')
      throw e
    }
  }

  return (
    <div className="settings">
      <SideIndex items={index} />
      <div className="settings__sections">
        {app.managedByConfig.length > 0 && (
          <Notice tone="accent">
            <b>{product.slug}.json</b> in the repository sets {app.managedByConfig.join(', ')} on every deployment. To change those, edit the file and push; changes made here are overwritten by the next deploy. Everything else is yours.
          </Notice>
        )}
        <GeneralSection app={app} onSave={save} />
        {showDomains && (
          <DomainsSection
            slug={app.slug}
            baseDomain={meta.baseDomain}
            domains={domains.data}
            loading={domains.loading}
            error={domains.error}
            onAdd={async (domain) => {
              try {
                await api.addDomain(app.name, domain)
                toast.notify(`Added ${domain}. Create the two records at your DNS provider.`)
                await domains.reload()
              } catch (e) {
                fail(e, 'Could not add the domain.')
                throw e
              }
            }}
            onRemove={async (domain) => {
              try {
                await api.removeDomain(app.name, domain)
                toast.notify(`Removed ${domain}.`)
                await domains.reload()
              } catch (e) {
                fail(e, 'Could not remove the domain.')
              }
            }}
          />
        )}
        <BuildSection app={app} onSave={save} />
        {showSignIn && <SignInSection app={app} gating={meta.authGating} workspaceAdmin={me.workspace.role !== 'member'} onSave={save} />}
        <SizeSection app={app} onSave={save} />
        <VariablesSection
          vars={env.data}
          loading={env.loading}
          error={env.error}
          onSave={async (vars) => {
            try {
              env.setData(await api.setEnv(app.name, vars))
              const n = Object.keys(vars).length
              toast.notify(n === 1 ? `Saved ${Object.keys(vars)[0]}. Redeploy to apply it.` : `Saved ${n} variables. Redeploy to apply them.`)
            } catch (e) {
              fail(e, 'Could not save.')
            }
          }}
          onRemove={async (key) => {
            try {
              await api.deleteEnv(app.name, key)
              toast.notify(`Removed ${key}. Redeploy to apply.`)
              await env.reload()
            } catch (e) {
              fail(e, 'Could not remove it.')
            }
          }}
        />
        <AddOnsSection
          app={app}
          onProvisionDatabase={async () => {
            try {
              await api.provisionDatabase(app.name)
              toast.notify('Database ready. DATABASE_URL is set; redeploying to pick it up.')
              await Promise.all([reloadApp(), env.reload()])
            } catch (e) {
              fail(e, 'Could not create the database.')
            }
          }}
          onCache={async (enable) => {
            try {
              if (enable) await api.enableCache(app.name)
              else await api.disableCache(app.name)
              toast.notify(enable ? 'Redis added. Redeploying with REDIS_URL set.' : 'Redis removed. Redeploying.')
              await reloadApp()
            } catch (e) {
              fail(e, 'Could not change the cache.')
            }
          }}
          onFlushCache={async () => {
            try {
              const d = await api.flushCache(app.name)
              toast.notify(`Flushing Redis: ${app.name} is restarting as deployment #${d.number}.`)
              await reloadApp()
              navigate(`/apps/${app.name}/deployments`)
            } catch (e) {
              fail(e, 'Could not flush Redis.')
            }
          }}
          onStorage={async (enable, days) => {
            try {
              if (enable) await api.enableStorage(app.name, days)
              else await api.disableStorage(app.name)
              toast.notify(enable ? 'Storage ready. Redeploying with S3_BUCKET set.' : 'Storage removed. Redeploying.')
              await reloadApp()
            } catch (e) {
              fail(e, 'Could not change storage.')
            }
          }}
        />
        <NotificationsSection
          app={app}
          configured={!!notif.data?.slackConfigured}
          onChange={async (on) => {
            try {
              await api.setNotify(app.name, on)
              toast.notify(on ? 'Deployments will be posted to Slack.' : 'Deployments will not be posted for this app.')
              await reloadApp()
            } catch (e) {
              fail(e, 'Could not change notifications.')
              throw e
            }
          }}
        />
        <DangerSection
          app={app}
          onDelete={async () => {
            try {
              await api.deleteApp(app.name)
              toast.notify(`Deleting ${app.name}. Its address stops working in a minute or two.`)
              navigate('/')
            } catch (e) {
              fail(e, 'Could not delete the app.')
            }
          }}
        />
      </div>
    </div>
  )
}
