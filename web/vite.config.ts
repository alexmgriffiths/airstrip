import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'
import { mockApi } from './mock/api.ts'

// Local dev: the Go control plane runs on :8080 and owns every non-UI route.
// With MOCK_API=1 (`npm run dev:mock`) an in-memory stand-in answers instead,
// so the UI can be previewed with nothing else running.
const api = 'http://localhost:8080'
const mock = !!process.env.MOCK_API

export default defineConfig({
  base: '/',
  plugins: [react(), ...(mock ? [mockApi()] : [])],
  server: {
    port: 5173,
    proxy: mock
      ? undefined
      : {
          '/api': api,
          '/auth': api,
          '/webhooks': api,
          '/setup': api,
        },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
  },
})
