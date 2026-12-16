import { useCallback, useEffect, useMemo, useState } from 'react'
import { Outlet, useOutletContext } from 'react-router-dom'
import { api, ApiError } from '../../api/client'
import type { App, DbResult, DbTable } from '../../api/types'
import { DatabaseLimitsChip } from '../../components/database/DatabaseLimitsChip'
import { DatabaseNotice } from '../../components/database/DatabaseNotice'
import { useDatabaseControls } from '../../components/database/controls'
import { SqlConsole, type SqlMode } from '../../components/database/SqlConsole'
import { bytes, count } from '../../lib/format'
import { usePoll } from '../../lib/usePoll'
import { Button } from '../../ui/Button/Button'
import { Card, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { DataGrid, type GridSort } from '../../ui/DataGrid/DataGrid'
import { Drawer, DrawerSpacer } from '../../ui/Drawer/Drawer'
import { EmptyState, ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Select } from '../../ui/Form/Input'
import { Table } from '../../ui/Table/Table'
import { Tabs } from '../../ui/Tabs/Tabs'
import { useApp } from '../AppDetail'
import './Database.css'

// Sub-routes render inside this layout's Outlet, so the app comes through here, not useApp().
type DbContext = { app: App; tables: DbTable[]; reloadTables: () => Promise<void> }
export const useDb = () => useOutletContext<DbContext>()

const DRAWER_H = '46vh'

/**
 * The Database tab: a banner when the database is not simply fine, sub-tabs
 * for Tables and Schema, the limits chip ("Postgres · 10 connections · 2 GB",
 * or the state), and a SQL console that slides up over either. When a query
 * has results they replace the main area until dismissed.
 */
export function Database() {
  const { app, reloadApp } = useApp()
  const db = useDatabaseControls(app, reloadApp)
  // While the database is still empty, re-read the table list: an app
  // usually creates its tables on its first request, often after this tab
  // was opened. Once tables exist the list stays put (Refresh re-reads it),
  // so nothing shifts under someone who is browsing.
  const [empty, setEmpty] = useState(true)
  const tables = usePoll(() => api.dbTables(app.name), { deps: [app.name], intervalMs: 10_000, active: empty })
  useEffect(() => {
    setEmpty((tables.data?.length ?? 0) === 0)
  }, [tables.data])
  const base = `/apps/${app.name}/database`

  const [open, setOpen] = useState(false)
  const [sql, setSql] = useState('')
  const [mode, setMode] = useState<SqlMode>('read')
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<DbResult | null>(null)
  const [error, setError] = useState<string | null>(null)

  const run = useCallback(async () => {
    setRunning(true)
    setError(null)
    try {
      const r = await api.dbQuery(app.name, sql, mode === 'write')
      setResult(r)
      if (r.command !== 'SELECT' && r.columns.length === 0) void tables.reload()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'The query could not be run.')
    } finally {
      setRunning(false)
    }
  }, [app.name, sql, mode, tables])

  const close = useCallback(() => setOpen(false), [])

  if (tables.error && !tables.data) {
    return <ErrorNote actions={<Button size="sm" onClick={() => void tables.reload()}>Retry</Button>}>{tables.error}</ErrorNote>
  }
  if (!tables.data) return <SkeletonTable rows={6} cols={5} />

  const showResult = result !== null && result.columns.length > 0

  return (
    <div className="db">
      <DatabaseNotice database={app.database} canResume={db.canResume} onResume={db.onResume} reliableStorageGb={db.reliable?.storageGb} settingsTo={db.settingsTo} />
      <div className="db__bar">
        <Tabs
          ariaLabel="Database sections"
          items={[
            { to: base, label: 'Tables', end: true },
            { to: `${base}/schema`, label: 'Schema' },
          ]}
        />
        <div className="db__bar-actions">
          {app.database && <DatabaseLimitsChip database={app.database} canResume={db.canResume} onResume={db.onResume} reliable={db.reliable} settingsTo={db.settingsTo} />}
          {showResult && (
            <Button size="sm" variant="ghost" onClick={() => setResult(null)}>
              Back to tables
            </Button>
          )}
          <Button size="sm" variant={open ? 'secondary' : 'primary'} onClick={() => setOpen((v) => !v)}>
            {open ? 'Hide console' : 'SQL console'}
          </Button>
        </div>
      </div>

      {showResult ? (
        <div className="stack">
          <div className="row row--between row--wrap">
            <span className="small muted">
              Query result · {result.rowCount.toLocaleString('en')} rows{result.truncated && ' (first 500)'} · {result.durationMs} ms
            </span>
          </div>
          <DataGrid columns={result.columns} rows={result.rows} maxHeight="60vh" />
        </div>
      ) : (
        <Outlet context={{ app, tables: tables.data, reloadTables: tables.reload } satisfies DbContext} />
      )}

      <DrawerSpacer open={open} height={DRAWER_H} />
      <Drawer open={open} onClose={close} height={DRAWER_H} title={<>SQL console <Chip mono>{app.name}</Chip></>}>
        <SqlConsole appName={app.name} sql={sql} onChange={setSql} mode={mode} onMode={setMode} onRun={() => void run()} running={running} result={result} error={error} />
      </Drawer>
    </div>
  )
}

const PAGE = 50

/** Tables sub-tab: a picker, then the typed grid with sorting and paging. */
export function DatabaseTables() {
  const { app, tables, reloadTables } = useDb()
  const [key, setKey] = useState<string>(() => (tables[0] ? `${tables[0].schema}.${tables[0].name}` : ''))
  const [offset, setOffset] = useState(0)
  const [sort, setSort] = useState<GridSort | null>(null)
  const table = useMemo(() => tables.find((t) => `${t.schema}.${t.name}` === key) ?? tables[0], [tables, key])

  const page = usePoll(
    () => api.dbRows(app.name, key, { limit: PAGE, offset, sort: sort?.column, dir: sort?.dir }),
    { deps: [app.name, key, offset, sort?.column, sort?.dir] },
  )

  useEffect(() => {
    if (!tables.some((t) => `${t.schema}.${t.name}` === key) && tables[0]) setKey(`${tables[0].schema}.${tables[0].name}`)
  }, [tables, key])

  if (tables.length === 0) {
    return (
      <EmptyState
        compact
        title="No tables yet"
        body="The database is attached but empty. Once the app creates tables they appear here (checked every few seconds). You can also create them from the SQL console."
        action={
          <Button size="sm" onClick={() => void reloadTables()}>
            Refresh
          </Button>
        }
      />
    )
  }

  const total = table?.rows ?? -1
  const hasMore = !!page.data?.result.truncated
  return (
    <div className="stack">
      <div className="db__pick">
        <Select
          mono
          value={key}
          onChange={(e) => {
            setKey(e.target.value)
            setOffset(0)
            setSort(null)
          }}
          aria-label="Table"
          style={{ width: 260 }}
        >
          {tables.map((t) => (
            <option key={`${t.schema}.${t.name}`} value={`${t.schema}.${t.name}`}>
              {t.schema === 'public' ? t.name : `${t.schema}.${t.name}`}
            </option>
          ))}
        </Select>
        {table && (
          <span className="small dim">
            ~{count(total)} rows · {bytes(table.sizeBytes)} · {table.columns.length} columns
          </span>
        )}
        <span className="grow" />
        <Button size="sm" variant="ghost" onClick={() => void page.reload()} loading={page.loading && !!page.data}>
          Refresh
        </Button>
      </div>

      {page.error && <ErrorNote>{page.error}</ErrorNote>}
      {page.loading && !page.data && <SkeletonTable rows={8} cols={5} />}
      {page.data && (
        <div className={`stack${page.refreshing ? ' is-stale' : ''}`}>
          <DataGrid
            columns={page.data.table.columns}
            rows={page.data.result.rows}
            sort={sort}
            onSort={(c) => {
              setOffset(0)
              setSort((s) => (s?.column === c ? { column: c, dir: s.dir === 'asc' ? 'desc' : 'asc' } : { column: c, dir: 'asc' }))
            }}
            maxHeight="62vh"
            emptyText="This table has no rows."
          />
          <div className="db__pager">
            <span className="small dim">
              {page.data.result.rows.length === 0 ? 'No rows' : `Rows ${offset + 1}–${offset + page.data.result.rows.length}${total >= 0 ? ` of ~${count(total)}` : ''}`}
            </span>
            <span className="row" style={{ gap: 6 }}>
              <Button size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
                ‹ Previous
              </Button>
              <Button size="sm" disabled={!hasMore} onClick={() => setOffset(offset + PAGE)}>
                Next ›
              </Button>
            </span>
          </div>
        </div>
      )}
    </div>
  )
}

/** Schema sub-tab: every table's columns, types and keys. */
export function DatabaseSchema() {
  const { tables } = useDb()
  if (tables.length === 0) return <EmptyState compact title="No tables yet" body="Once the app creates tables their columns appear here." />
  return (
    <div className="stack stack--lg">
      {tables.map((t) => (
        <Card key={`${t.schema}.${t.name}`}>
          <CardHeader title={<span className="mono">{t.schema === 'public' ? t.name : `${t.schema}.${t.name}`}</span>} description={`~${count(t.rows)} rows · ${bytes(t.sizeBytes)}`} />
          <Table>
            <thead>
              <tr>
                <th>Column</th>
                <th>Type</th>
                <th>Nullable</th>
                <th>Key</th>
              </tr>
            </thead>
            <tbody>
              {t.columns.map((c) => (
                <tr key={c.name}>
                  <td className="is-key">{c.name}</td>
                  <td className="mono small">{c.type}</td>
                  <td className="small muted">{c.nullable ? 'yes' : 'no'}</td>
                  <td>{c.primaryKey && <Chip tone="accent">primary key</Chip>}</td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      ))}
    </div>
  )
}
