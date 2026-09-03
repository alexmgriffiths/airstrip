import type { Preview } from '@storybook/react-vite'
import { useEffect } from 'react'
import { MemoryRouter } from 'react-router-dom'
import '../src/index.css'

/*
 * Every story renders inside a MemoryRouter (components use Link/NavLink)
 * and can pin the current URL with `parameters.router.path`. The toolbar
 * theme switch stamps data-theme on <html>, which the tokens honour.
 */
const preview: Preview = {
  globalTypes: {
    theme: {
      description: 'Colour scheme',
      toolbar: {
        title: 'Theme',
        icon: 'mirror',
        items: [
          { value: 'system', title: 'System' },
          { value: 'light', title: 'Light' },
          { value: 'dark', title: 'Dark' },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: { theme: 'system' },
  parameters: {
    layout: 'centered',
    backgrounds: { disable: true },
    controls: { expanded: false },
    options: {
      storySort: { order: ['Foundations', 'Primitives', 'Navigation', 'Deployments', 'Apps', 'Screens'] },
    },
  },
  decorators: [
    (Story, ctx) => {
      const theme = ctx.globals.theme as string
      useEffect(() => {
        const root = document.documentElement
        if (theme === 'light' || theme === 'dark') root.dataset.theme = theme
        else delete root.dataset.theme
      }, [theme])
      const path = (ctx.parameters.router as { path?: string } | undefined)?.path ?? '/'
      return (
        <MemoryRouter initialEntries={[path]}>
          <Story />
        </MemoryRouter>
      )
    },
  ],
}

export default preview
