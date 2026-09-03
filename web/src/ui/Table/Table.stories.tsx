import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { relativeTime } from '../../lib/time'
import { Card } from '../Card/Card'
import { Chip } from '../Chip/Chip'
import { KeyValue, Table } from './Table'

const meta = {
  title: 'Primitives/Table',
  component: Table,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Table>

export default meta
type Story = StoryObj<typeof meta>

export const InCard: Story = {
  args: { children: null },
  render: () => (
    <Card>
      <Table>
        <thead>
          <tr>
            <th>Name</th>
            <th>Last changed</th>
            <th aria-label="Actions" />
          </tr>
        </thead>
        <tbody>
          {fx.envVars.map((v) => (
            <tr key={v.key}>
              <td className="is-key">{v.key}</td>
              <td className="small muted">
                {relativeTime(v.updatedAt)} by {v.updatedBy}
              </td>
              <td className="is-right">
                <Chip>write-only</Chip>
              </td>
            </tr>
          ))}
        </tbody>
      </Table>
    </Card>
  ),
}

export const KeyValues: Story = {
  args: { children: null },
  render: () => (
    <div style={{ maxWidth: 520 }}>
      <KeyValue
        items={[
          { key: 'Repository', value: <span className="mono">fufild/sandbox-echo</span> },
          { key: 'Address', value: <span className="mono">echo.sandbox.fufild.com</span> },
          { key: 'Build', value: 'Auto-detect · Next.js' },
          {
            key: 'Add-ons',
            value: (
              <span className="row" style={{ gap: 6 }}>
                <Chip tone="ok">Postgres</Chip>
                <Chip tone="accent">Sign-in</Chip>
              </span>
            ),
          },
        ]}
      />
    </div>
  ),
}
