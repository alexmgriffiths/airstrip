import { useState } from 'react'
import type { DbResult } from '../../api/types'
import { Button } from '../../ui/Button/Button'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SegmentedControl } from '../../ui/SegmentedControl/SegmentedControl'
import '../../ui/Actions/Actions.css'
import './SqlConsole.css'

export type SqlMode = 'read' | 'write'

/**
 * The console body: mode, editor, run, and the outcome line. Results are
 * shown by the page in the main area, so this stays small enough to live in
 * a drawer. Every run, read or write, is recorded in the activity log. In
 * read-and-write mode, Run (and ⌘↵) first asks; a second ⌘↵ confirms.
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
  // The statement the question was asked about: editing it, leaving write
  // mode, or a run starting withdraws the question.
  const [askedSql, setAskedSql] = useState<string | null>(null)
  const asking = write && !running && askedSql === sql
  const submit = () => {
    if (!sql.trim() || running) return
    if (write && !asking) {
      setAskedSql(sql)
      return
    }
    onRun()
  }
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
        {asking ? (
          <span className="confirm" role="group" aria-label="Change data?">
            <span className="confirm__q">Change data in {appName}?</span>
            <Button variant="danger" size="sm" onClick={onRun} loading={running}>
              Run
            </Button>
            <Button size="sm" onClick={() => setAskedSql(null)} disabled={running}>
              Cancel
            </Button>
          </span>
        ) : (
          <Button variant={write ? 'danger' : 'primary'} size="sm" onClick={submit} loading={running} disabled={!sql.trim()}>
            Run
          </Button>
        )}
      </div>
      <textarea
        className={`sqlc__editor${write ? ' is-write' : ''}`}
        value={sql}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
            e.preventDefault()
            submit()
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
