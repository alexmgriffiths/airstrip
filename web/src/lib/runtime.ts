import type { App, Runtime, RuntimeChoice } from '../api/types'

/** The industry words, so a less technical person has less to learn. */
export const runtimeLabel: Record<Runtime, string> = { static: 'Static site', serverless: 'Serverless', container: 'Container' }

/** One line under each option. */
export const runtimeBlurb: Record<Runtime, string> = {
  static: 'Files on a CDN. Nothing runs.',
  serverless: 'Runs per request. Idle costs nothing.',
  container: 'A server that stays up.',
}

/** What the fourth step of a deployment is called for this runtime: publishing files, or rolling a container out. */
export const rolloutWord = (runtime: Runtime | undefined) => (runtime === 'container' || !runtime ? 'Rollout' : 'Publish')

/** Whether anything of the app runs on the platform: logs to read, variables to hand it, a database it can reach. */
export const hasServer = (runtime: Runtime | undefined) => runtime !== 'static'

/** The hint under the runtime control: what was detected and when to change it. */
export function runtimeHint(runtime: Runtime, framework: string, reason: string): string {
  const fw = frameworkName(framework)
  const change = runtime === 'container' ? '' : ' Change this only if the app needs a server that stays up.'
  if (reason) return `${reason}${change}`
  if (runtime === 'serverless') return `${fw} deploys serverless through its adapter.${change}`
  if (runtime === 'static') return `${fw} builds static files; nothing runs.${change}`
  return `${fw} runs as a container.`
}

export function frameworkName(fw: string): string {
  const names: Record<string, string> = {
    next: 'Next.js', vite: 'Vite', 'create-react-app': 'Create React App', astro: 'Astro', sveltekit: 'SvelteKit', nuxt: 'Nuxt', remix: 'Remix',
    node: 'Node', python: 'Python', go: 'Go', static: 'Plain HTML', dockerfile: 'Dockerfile', unknown: 'This app',
  }
  return names[fw] ?? fw
}

/** The choice for a runtime, from the API's table; everything allowed when the API has not said. */
export function choiceFor(choices: RuntimeChoice[] | undefined, runtime: Runtime): RuntimeChoice {
  return choices?.find((c) => c.runtime === runtime) ?? { runtime, label: runtimeLabel[runtime], ok: true }
}

/** A container app whose repository could run serverless or static: the offer, never applied on its own. */
export function couldRunCheaper(app: Pick<App, 'runtime' | 'detectedRuntime' | 'runtimes'>): Runtime | null {
  if (app.runtime !== 'container' || !app.detectedRuntime || app.detectedRuntime === 'container') return null
  return choiceFor(app.runtimes, app.detectedRuntime).ok ? app.detectedRuntime : null
}
