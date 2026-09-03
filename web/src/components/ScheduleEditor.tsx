import { useState } from 'react'
import type { App, CronJobInput } from '../api/types'
import { limitLabel } from '../pages/app/Jobs'
import { Button } from '../ui/Button/Button'
import { ErrorNote } from '../ui/Feedback/Feedback'
import { Field } from '../ui/Form/Field'
import { Select } from '../ui/Form/Input'
import { Switch } from '../ui/Form/Switch'
import { Popover } from '../ui/Popover/Popover'
import { describeSchedule, ScheduleBuilder } from '../ui/ScheduleBuilder/ScheduleBuilder'
import { ApiError } from '../api/client'
import './ScheduleEditor.css'

const LIMITS = [15, 30, 60, 180, 360]

/**
 * A job app's schedule where it is shown: in the header. The text is the
 * trigger; the popover holds the sentence builder, the time limit and the
 * pause switch. Saving redeploys the app with its live image.
 */
export function ScheduleEditor({ app, onSave, disabled }: { app: App; onSave: (patch: CronJobInput) => Promise<void>; disabled?: boolean }) {
  const job = app.job
  const [open, setOpen] = useState(false)
  const [schedule, setSchedule] = useState(job?.schedule ?? '0 9 * * *')
  const [limit, setLimit] = useState(job?.timeoutMinutes ?? 60)
  const [enabled, setEnabled] = useState(job?.enabled ?? true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const reset = () => {
    setSchedule(job?.schedule ?? '0 9 * * *')
    setLimit(job?.timeoutMinutes ?? 60)
    setEnabled(job?.enabled ?? true)
    setError(null)
  }
  const dirty = schedule !== (job?.schedule ?? '') || limit !== (job?.timeoutMinutes ?? 60) || enabled !== (job?.enabled ?? true)

  async function save() {
    setSaving(true)
    setError(null)
    try {
      await onSave({ schedule, timeoutMinutes: limit, enabled })
      setOpen(false)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Could not save the schedule.')
    } finally {
      setSaving(false)
    }
  }

  if (!job) return null
  return (
    <Popover
      open={open}
      onClose={() => {
        setOpen(false)
        reset()
      }}
      trigger={
        <button
          type="button"
          className={`schedtrig${job.enabled ? '' : ' is-paused'}`}
          onClick={() => {
            reset()
            setOpen((o) => !o)
          }}
          disabled={disabled}
          aria-expanded={open}
          title="Change the schedule"
        >
          {job.enabled ? `runs ${job.scheduleText}` : `paused · ${job.scheduleText}`}
          <span className="schedtrig__caret" aria-hidden="true">
            ⌄
          </span>
        </button>
      }
    >
      <div className="stack">
        <Field label="Runs" htmlFor="sched-when">
          <ScheduleBuilder id="sched-when" value={schedule} onChange={setSchedule} />
        </Field>
        <div className="grid-2">
          <Field label="Time limit" htmlFor="sched-limit" hint="A run past this is stopped.">
            <Select id="sched-limit" value={limit} onChange={(e) => setLimit(Number(e.target.value))}>
              {LIMITS.map((l) => (
                <option key={l} value={l}>
                  {limitLabel(l)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Status" htmlFor="sched-on">
            <Switch checked={enabled} onChange={setEnabled} label={enabled ? 'Running on schedule' : 'Paused'} />
          </Field>
        </div>
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="row row--between">
          <span className="small dim">{schedule.trim() ? `Will run ${describeSchedule(schedule)}. Saving redeploys.` : ''}</span>
          <span className="row">
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                setOpen(false)
                reset()
              }}
            >
              Cancel
            </Button>
            <Button size="sm" variant="primary" onClick={() => void save()} loading={saving} disabled={!dirty || !schedule.trim()}>
              Save
            </Button>
          </span>
        </div>
      </div>
    </Popover>
  )
}
