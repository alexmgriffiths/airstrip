import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Navigate, RouterProvider } from 'react-router-dom'
import './index.css'
import { applyTheme, readTheme } from './lib/theme'
import { RouteError } from './components/RouteError'
import { SessionProvider } from './components/Session'
import { Shell } from './components/Shell'
import { Admin } from './pages/Admin'
import { AppDetail } from './pages/AppDetail'
import { Apps } from './pages/Apps'
import { NewApp } from './pages/NewApp'
import { NotFound } from './pages/NotFound'
import { Database, DatabaseSchema, DatabaseTables } from './pages/app/Database'
import { Deployments } from './pages/app/Deployments'
import { Logs } from './pages/app/Logs'
import { Egress } from './pages/app/Egress'
import { Jobs } from './pages/app/Jobs'
import { Metrics } from './pages/app/Metrics'
import { Runs } from './pages/app/Runs'
import { Overview } from './pages/app/Overview'
import { Settings } from './pages/app/Settings'
import { Storage } from './pages/app/Storage'
import { ToastProvider } from './ui/Toast/Toast'

// Before the first paint, so a remembered choice never flashes the other theme.
applyTheme(readTheme())

const router = createBrowserRouter([
  {
    element: (
      <SessionProvider>
        <Shell />
      </SessionProvider>
    ),
    // Every child route has its own error element so a crash renders inside
    // the shell; this one only catches the shell itself failing.
    errorElement: <RouteError />,
    children: [
      { path: 'new', element: <NewApp />, errorElement: <RouteError /> },
      { index: true, element: <Apps />, errorElement: <RouteError /> },
      {
        path: 'apps/:name',
        element: <AppDetail />,
        errorElement: <RouteError />,
        children: [
          { index: true, element: <Overview /> },
          { path: 'deployments', element: <Deployments /> },
          { path: 'logs', element: <Logs /> },
          { path: 'jobs', element: <Jobs /> },
          { path: 'runs', element: <Runs /> },
          { path: 'metrics', element: <Metrics /> },
          { path: 'egress', element: <Egress /> },
          {
            path: 'database',
            element: <Database />,
            errorElement: <RouteError />,
            children: [
              { index: true, element: <DatabaseTables /> },
              { path: 'schema', element: <DatabaseSchema /> },
            ],
          },
          { path: 'storage', element: <Storage /> },
          { path: 'settings', element: <Settings /> },
          // Old tab URL from the first UI; variables now live in Settings.
          { path: 'variables', element: <Navigate to="../settings#variables" replace /> },
        ],
      },
      { path: 'admin', element: <Admin />, errorElement: <RouteError /> },
      { path: '*', element: <NotFound /> },
    ],
  },
])

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>
  </StrictMode>,
)
