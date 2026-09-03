import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import * as fx from '../../fixtures'
import { DataGrid, type GridSort } from './DataGrid'

const meta = {
  title: 'Database/DataGrid',
  component: DataGrid,
  parameters: { layout: 'padded' },
  args: { columns: fx.dbTables[3].columns, rows: fx.userRows(0, 12) },
} satisfies Meta<typeof DataGrid>

export default meta
type Story = StoryObj<typeof meta>

export const Users: Story = {}
export const Items: Story = { args: { columns: fx.dbTables[1].columns, rows: fx.itemRows(0, 12) } }
export const QueryResult: Story = { args: { columns: fx.aggregateResult.columns, rows: fx.aggregateResult.rows } }
export const Empty: Story = { args: { rows: [], emptyText: 'This table has no rows yet.' } }

function Sortable() {
  const [sort, setSort] = useState<GridSort | null>({ column: 'id', dir: 'desc' })
  return (
    <DataGrid
      columns={fx.dbTables[3].columns}
      rows={fx.userRows(0, 12)}
      sort={sort}
      onSort={(c) => setSort((s) => (s?.column === c ? { column: c, dir: s.dir === 'asc' ? 'desc' : 'asc' } : { column: c, dir: 'asc' }))}
    />
  )
}
export const SortableHeaders: Story = { render: () => <Sortable /> }
export const Scrolling: Story = { args: { columns: fx.dbTables[1].columns, rows: fx.itemRows(0, 200), maxHeight: 360 } }
