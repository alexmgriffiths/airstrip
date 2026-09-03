import type { DbResult } from '../../api/types'
import { Button } from '../../ui/Button/Button'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SegmentedControl } from '../../ui/SegmentedControl/SegmentedControl'
import './SqlConsole.css'

export type SqlMode = 'read' | 'write'

/**
 * The console body: mode, editor, run, and the outcome line. Results are
 * shown by the page in the main area, so this stays small enough to live in
 * a drawer. Every run, read or write, is recorded in the activity log.
 */
export function SqlConsole({
  appName,
  sql,
  onChange,
  mode,
  onMode,
  onRun,
  running,
  result,
  error,
}: {
  appName: string
  sql: string
  onChange: (sql: string) => void
  mode: SqlMode
  onMode: (m: SqlMode) => void
  onRun: () => void
  running?: boolean
  result?: DbResult | null
  error?: string | null
}) {
  const write = mode === 'write'
  return (
    <div className="sqlc">
      <div className="sqlc__bar">
        <SegmentedControl
          ariaLabel="Mode"
          size="sm"
          value={mode}
          onChange={onMode}
          options={[
            { value: 'read', label: 'Read only' },
            { value: 'write', label: 'Read and write', tone: 'danger' },
          ]}
        />
        <span className={`sqlc__hint${write ? ' is-danger' : ''}`}>
          {write ? `Statements can change data in ${appName}'s database. Recorded in the activity log with who ran them.` : 'One statement · 5 s limit · 500 rows · recorded in the activity log'}
        </span>
        <span className="sqlc__spacer" />
        <Button variant={write ? 'danger' : 'primary'} size="sm" onClick={onRun} loading={running} disabled={!sql.trim()}>
          Run
        </Button>
      </div>
      <textarea
        className={`sqlc__editor${write ? ' is-write' : ''}`}
        value={sql}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && sql.trim() && !running) {
            e.preventDefault()
            onRun()
          }
        }}
        placeholder={`select * from users order by created_at desc limit 20;\n\n⌘↵ runs it`}
        spellCheck={false}
        autoCapitalize="off"
        autoCorrect="off"
        aria-label="SQL"
      />
      {error && <ErrorNote>{error}</ErrorNote>}
      {result && !error && (
        <p className="sqlc__outcome" role="status">
          <span className="mono">{result.command}</span> · {result.rowCount.toLocaleString('en')} {result.command === 'SELECT' || result.columns.length > 0 ? 'rows' : 'rows affected'}
          {result.truncated && ' (first 500 shown)'} · {result.durationMs} ms
          {result.columns.length > 0 && <span className="dim"> · results are above</span>}
        </p>
      )}
    </div>
  )
}
