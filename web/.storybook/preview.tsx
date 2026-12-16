import { OpenFeatureProvider } from '@openfeature/react-sdk'
import type { Preview } from '@storybook/react-vite'
import { useEffect } from 'react'
import { applyFeatures, defaultFeatures } from '../src/lib/features'
import { MemoryRouter } from 'react-router-dom'
import '../src/index.css'

/*
 * Every story renders inside a MemoryRouter (components use Link/NavLink)
 * and can pin the current URL with `parameters.router.path`. The toolbar
 * theme switch stamps data-theme on <html>, which the tokens honour. Feature
 * flags come from the toolbar too: every flag is on except app sign-in
 * gating, which the "Sign-in gating" switch turns on for stories that show it.
 */
const storyFlags = (signInGating: boolean) => ({ ...defaultFeatures, 'app-sign-in-gating': signInGating })

// Seed before the first story renders, so nothing flashes between fallback and flag.
void applyFeatures(storyFlags(false), { userId: 'story', workspaceId: 'story' })

const preview: Preview = {
  globalTypes: {
    theme: {
      description: 'Color scheme',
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
    signInGating: {
      description: 'The app-sign-in-gating feature flag',
      toolbar: {
        title: 'Sign-in gating',
        icon: 'lock',
        items: [
          { value: 'off', title: 'Sign-in gating off' },
          { value: 'on', title: 'Sign-in gating on' },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: { theme: 'system', signInGating: 'off' },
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
      const signInGating = ctx.globals.signInGating === 'on'
      useEffect(() => {
        void applyFeatures(storyFlags(signInGating), { userId: 'story', workspaceId: 'story' })
      }, [signInGating])
      useEffect(() => {
        const root = document.documentElement
        if (theme === 'light' || theme === 'dark') root.dataset.theme = theme
        else delete root.dataset.theme
      }, [theme])
      const path = (ctx.parameters.router as { path?: string } | undefined)?.path ?? '/'
      return (
        <OpenFeatureProvider suspendUntilReady={false} suspendWhileReconciling={false}>
          <MemoryRouter initialEntries={[path]}>
            <Story />
          </MemoryRouter>
        </OpenFeatureProvider>
      )
    },
  ],
}

export default preview
