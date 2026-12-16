import react from '@vitejs/plugin-react'
import { readFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import { mockApi } from './mock/api.ts'

// Local dev: the Go control plane runs on :8080 and owns every non-UI route.
// With MOCK_API=1 (`npm run dev:mock`) an in-memory stand-in answers instead,
// so the UI can be previewed with nothing else running.
const api = 'http://localhost:8080'
const mock = !!process.env.MOCK_API

// publicHosts is the hostname the control plane calls itself, which is the
// tunnel domain while developing against GitHub. PUBLIC_URL in the shell wins;
// otherwise it is read from api/.env, the one place it is configured.
function publicHosts(): string[] {
  let url = process.env.PUBLIC_URL
  if (!url) {
    try {
      const env = readFileSync(new URL('../api/.env', import.meta.url), 'utf8')
      url = /^PUBLIC_URL=(.*)$/m.exec(env)?.[1]?.trim()
    } catch {
      // no api/.env: localhost only
    }
  }
  if (!url) return []
  try {
    const host = new URL(url).hostname
    return host && host !== 'localhost' ? [host] : []
  } catch {
    return []
  }
}

export default defineConfig({
  base: '/',
  plugins: [react(), ...(mock ? [mockApi()] : [])],
  server: {
    port: 5173,
    // A tunnel serves the UI and the API on one public origin, which is what
    // the GitHub App flow needs: GitHub will not accept a localhost webhook.
    // The host comes from PUBLIC_URL (the environment, else api/.env), so a
    // reserved domain of any shape works without editing this file.
    allowedHosts: ['localhost', ...publicHosts()],
    proxy: mock
      ? undefined
      : {
          '/api': api,
          '/auth': api,
          '/webhooks': api,
          '/setup': api,
          '/otel': api,
        },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
  },
})
