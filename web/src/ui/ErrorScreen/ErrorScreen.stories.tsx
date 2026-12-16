import type { Meta, StoryObj } from '@storybook/react-vite'
import { Button } from '../Button/Button'
import { ErrorScreen } from './ErrorScreen'

const meta = {
  title: 'Primitives/ErrorScreen',
  component: ErrorScreen,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof ErrorScreen>

export default meta
type Story = StoryObj<typeof meta>

export const RuntimeError: Story = {
  args: {
    detail: `TypeError: can't access property "name", app is undefined\n    DatabaseTables (src/pages/app/Database.tsx:254:3)\n    renderWithHooks (react-dom_client.js:4213:37)`,
  },
}

export const Plain: Story = {}

export const NotFound: Story = {
  args: {
    title: 'Nothing here',
    message: "That address doesn't match anything in Airstrip.",
    actions: <Button to="/">Back to apps</Button>,
  },
}

export const Compact: Story = {
  args: { compact: true, title: 'This tab could not load', message: 'The Database tab hit an error. The other tabs still work.', detail: 'Error: connect ECONNREFUSED' },
}
