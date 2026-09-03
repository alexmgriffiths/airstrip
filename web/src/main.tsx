import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Navigate, RouterProvider } from 'react-router-dom'
import './index.css'
import { SessionProvider } from './components/Session'
import { Shell } from './components/Shell'
import { Admin } from './pages/Admin'
import { AppDetail } from './pages/AppDetail'
import { Apps } from './pages/Apps'
import { NewApp } from './pages/NewApp'
import { NotFound } from './pages/NotFound'
import { Deployments } from './pages/app/Deployments'
import { Logs } from './pages/app/Logs'
import { Overview } from './pages/app/Overview'
import { Settings } from './pages/app/Settings'
import { ToastProvider } from './ui/Toast/Toast'

const router = createBrowserRouter([
  {
    element: (
      <SessionProvider>
        <Shell />
      </SessionProvider>
    ),
    children: [
      { index: true, element: <Apps /> },
      { path: 'new', element: <NewApp /> },
      {
        path: 'apps/:name',
        element: <AppDetail />,
        children: [
          { index: true, element: <Overview /> },
          { path: 'deployments', element: <Deployments /> },
          { path: 'logs', element: <Logs /> },
          { path: 'settings', element: <Settings /> },
          // Old tab URLs from the first UI; variables and add-ons now live in Settings.
          { path: 'variables', element: <Navigate to="../settings#variables" replace /> },
          { path: 'database', element: <Navigate to="../settings#addons" replace /> },
        ],
      },
      { path: 'admin', element: <Admin /> },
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
