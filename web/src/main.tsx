import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Navigate, RouterProvider } from 'react-router-dom'
import './index.css'
import { recordRoute, routePattern } from './lib/telemetry'
import { applyTheme, readTheme } from './lib/theme'
import { RouteError } from './components/RouteError'
import { SessionProvider } from './components/Session'
import { Shell } from './components/Shell'
import { Account } from './pages/Account'
import { AppDetail } from './pages/AppDetail'
import { InvitePage } from './pages/InvitePage'
import { Operator, OperatorActivity, OperatorDatabase, OperatorPeople, OperatorWorkspaces } from './pages/Operator'
import { Welcome } from './pages/Welcome'
import { WorkspaceSettings } from './pages/WorkspaceSettings'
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
      { path: 'welcome', element: <Welcome />, errorElement: <RouteError /> },
      { path: 'account', element: <Account />, errorElement: <RouteError /> },
      { path: 'workspace', element: <WorkspaceSettings />, errorElement: <RouteError /> },
      // The old admin page: its workspace cards live in Workspace settings, the platform ones on /operator.
      { path: 'admin', element: <Navigate to="/workspace" replace /> },
      {
        path: 'operator',
        element: <Operator />,
        errorElement: <RouteError />,
        children: [
          { index: true, element: <OperatorWorkspaces /> },
          { path: 'people', element: <OperatorPeople /> },
          { path: 'database', element: <OperatorDatabase /> },
          { path: 'activity', element: <OperatorActivity /> },
        ],
      },
      { path: '*', element: <NotFound /> },
    ],
  },
  {
    // Works signed out: the session is optional here, and sign-in comes back to this URL.
    path: 'invite/:token',
    element: (
      <SessionProvider anonymousOk>
        <InvitePage />
      </SessionProvider>
    ),
    errorElement: <RouteError />,
  },
])

// One span per navigation, named after the matched route pattern ("route /apps/:name/deployments").
// The router's state changes for more than navigations, so only a new location key counts.
let lastLocation = ''
function trackRoute(state: typeof router.state) {
  if (state.navigation.state !== 'idle' || state.location.key === lastLocation) return
  lastLocation = state.location.key
  recordRoute(routePattern(state.matches.map((m) => m.route.path)), state.location.pathname)
}
trackRoute(router.state)
router.subscribe(trackRoute)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>
  </StrictMode>,
)
