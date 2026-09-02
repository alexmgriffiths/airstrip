import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, RouterProvider } from 'react-router-dom'
import './index.css'
import { SessionProvider } from './components/Session'
import { Shell } from './components/Shell'
import { ToastProvider } from './components/Toast'
import { Admin } from './pages/Admin'
import { AppDetail } from './pages/AppDetail'
import { Apps } from './pages/Apps'
import { NewApp } from './pages/NewApp'
import { NotFound } from './pages/NotFound'
import { Database } from './pages/app/Database'
import { Deployments } from './pages/app/Deployments'
import { Logs } from './pages/app/Logs'
import { Settings } from './pages/app/Settings'
import { Variables } from './pages/app/Variables'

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
          { index: true, element: <Deployments /> },
          { path: 'logs', element: <Logs /> },
          { path: 'variables', element: <Variables /> },
          { path: 'database', element: <Database /> },
          { path: 'settings', element: <Settings /> },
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
