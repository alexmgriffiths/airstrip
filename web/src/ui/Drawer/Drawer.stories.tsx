import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import { Button } from '../Button/Button'
import { Drawer, DrawerSpacer } from './Drawer'

const meta = {
  title: 'Primitives/Drawer',
  component: Drawer,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Drawer>

export default meta
type Story = StoryObj<typeof meta>

function Demo() {
  const [open, setOpen] = useState(true)
  return (
    <div className="stack">
      <Button onClick={() => setOpen(true)}>Open drawer</Button>
      <p className="muted">Page content stays underneath. Press Escape or Close to dismiss.</p>
      <DrawerSpacer open={open} height={260} />
      <Drawer open={open} onClose={() => setOpen(false)} title="SQL console" height={260} actions={<Button size="sm" variant="primary">Run</Button>}>
        <p className="muted small">Drawer body.</p>
      </Drawer>
    </div>
  )
}

export const Open: Story = { args: { open: true, title: 'x', onClose: () => {}, children: null }, render: () => <Demo /> }
