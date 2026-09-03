import { useState } from 'react'
import type { DbResultColumn } from '../../api/types'
import { Chip } from '../Chip/Chip'
import './DataGrid.css'

export type GridColumn = DbResultColumn & { primaryKey?: boolean; nullable?: boolean }
export type GridSort = { column: string; dir: 'asc' | 'desc' }

const NUMERIC = /^(smallint|integer|bigint|int[248]?|numeric|decimal|real|double precision|float[48]?|oid|money)(\(.*\))?$/
const TEMPORAL = /^(timestamp|date|time|interval)/
const CODE = /^(json|jsonb|uuid|bytea|inet|cidr|macaddr|tsvector|xml)$/

export function kindOf(type: string): 'bool' | 'number' | 'time' | 'code' | 'text' {
  const t = type.toLowerCase()
  if (t === 'boolean' || t === 'bool') return 'bool'
  if (NUMERIC.test(t)) return 'number'
  if (TEMPORAL.test(t)) return 'time'
  if (CODE.test(t) || t.endsWith('[]')) return 'code'
  return 'text'
}

/**
 * The typed grid: Postgres type under every column name, primary keys
 * marked, booleans and nulls as chips, numbers right-aligned in mono, long
 * values truncated until you click the cell. Cells are Postgres text
 * output, which is why "t" and "f" mean true and false here.
 */
export function DataGrid({
  columns,
  rows,
  sort,
  onSort,
  emptyText = 'No rows.',
  maxHeight,
}: {
  columns: GridColumn[]
  rows: (string | null)[][]
  sort?: GridSort | null
  onSort?: (column: string) => void
  emptyText?: string
  maxHeight?: number | string
}) {
  const [open, setOpen] = useState<string | null>(null)
  return (
    <div className="grid-wrap" style={{ maxHeight }}>
      <table className="grid">
        <thead>
          <tr>
            {columns.map((c) => {
              const kind = kindOf(c.type)
              const active = sort?.column === c.name
              const head = (
                <>
                  <span className="grid__name">
                    {c.name}
                    {c.primaryKey && <span className="grid__pk" title="Primary key">pk</span>}
                    {active && <span className="grid__arrow" aria-hidden="true">{sort?.dir === 'desc' ? '↓' : '↑'}</span>}
                  </span>
                  <span className="grid__type">{c.type}</span>
                </>
              )
              return (
                <th key={c.name} className={`grid__th is-${kind}${active ? ' is-sorted' : ''}`} aria-sort={active ? (sort?.dir === 'desc' ? 'descending' : 'ascending') : undefined}>
                  {onSort ? (
                    <button type="button" className="grid__sort" onClick={() => onSort(c.name)}>
                      {head}
                    </button>
                  ) : (
                    head
                  )}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && (
            <tr>
              <td className="grid__empty" colSpan={Math.max(1, columns.length)}>
                {emptyText}
              </td>
            </tr>
          )}
          {rows.map((r, i) => (
            <tr key={i}>
              {r.map((v, j) => {
                const col = columns[j]
                const kind = col ? kindOf(col.type) : 'text'
                const id = `${i}:${j}`
                const isOpen = open === id
                return (
                  <td key={j} className={`grid__td is-${kind}${isOpen ? ' is-open' : ''}`} onClick={() => v !== null && v.length > 40 && setOpen(isOpen ? null : id)}>
                    <Cell value={v} kind={kind} open={isOpen} />
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function Cell({ value, kind, open }: { value: string | null; kind: ReturnType<typeof kindOf>; open: boolean }) {
  if (value === null) return <Chip>∅ null</Chip>
  if (kind === 'bool') return value === 't' || value === 'true' ? <Chip tone="ok">true</Chip> : <Chip>false</Chip>
  if (value === '') return <span className="grid__blank">empty</span>
  return (
    <span className={`grid__val${open ? ' is-open' : ''}`} title={open || value.length <= 40 ? undefined : value}>
      {value}
    </span>
  )
}
