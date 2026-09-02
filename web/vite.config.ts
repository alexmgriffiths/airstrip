import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// Local dev: the Go control plane runs on :8080 and owns every non-UI route.
const api = 'http://localhost:8080'

export default defineConfig({
  base: '/',
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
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
