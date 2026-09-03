import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import * as fx from '../../fixtures'
import { Drawer } from '../../ui/Drawer/Drawer'
import { SqlConsole, type SqlMode } from './SqlConsole'

const meta = {
  title: 'Database/SqlConsole',
  component: SqlConsole,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof SqlConsole>

export default meta
type Story = StoryObj<typeof meta>

function Demo({ initialMode = 'read', withResult, withError, inDrawer }: { initialMode?: SqlMode; withResult?: boolean; withError?: boolean; inDrawer?: boolean }) {
  const [sql, setSql] = useState('select u.email, count(i.id) as items\nfrom users u left join items i on i.user_id = u.id\ngroup by 1 order by 2 desc limit 20;')
  const [mode, setMode] = useState<SqlMode>(initialMode)
  const [running, setRunning] = useState(false)
  const body = (
    <SqlConsole
      appName="echo"
      sql={sql}
      onChange={setSql}
      mode={mode}
      onMode={setMode}
      running={running}
      onRun={() => {
        setRunning(true)
        setTimeout(() => setRunning(false), 700)
      }}
      result={withResult ? fx.aggregateResult : null}
      error={withError ? 'This statement would change data. Switch to Read and write to run it.' : null}
    />
  )
  if (!inDrawer) return <div style={{ height: 280 }}>{body}</div>
  return (
    <Drawer open title="SQL console" onClose={() => {}} height={300}>
      {body}
    </Drawer>
  )
}

const base = { appName: 'echo', sql: '', onChange: () => {}, mode: 'read' as const, onMode: () => {}, onRun: () => {} }
export const ReadOnly: Story = { args: base, render: () => <Demo /> }
export const ReadWrite: Story = { args: base, render: () => <Demo initialMode="write" /> }
export const WithResult: Story = { args: base, render: () => <Demo withResult /> }
export const WithError: Story = { args: base, render: () => <Demo withError /> }
export const InDrawer: Story = { args: base, render: () => <Demo inDrawer withResult /> }
