import { useState } from "react";
import { api, ApiError, failure } from "../../api/client";
import type { App, CronJob, CronJobInput, CronRun } from "../../api/types";
import { RunsTable, runLabel, runTone } from "../../components/RunsTable";
import { CeilingNote } from "../../components/settings/CeilingNote";
import { useFlag } from "../../lib/features";
import { reliableLimits } from "../../lib/limits";
import { useMeta } from "../../lib/session";
import { relativeTime } from "../../lib/time";
import { usePoll } from "../../lib/usePoll";
import { ConfirmButton } from "../../ui/Actions/ConfirmButton";
import { Button } from "../../ui/Button/Button";
import { Card, CardBody, CardFooter, CardHeader } from "../../ui/Card/Card";
import { Chip } from "../../ui/Chip/Chip";
import { EmptyState, ErrorNote, Notice } from "../../ui/Feedback/Feedback";
import { Field } from "../../ui/Form/Field";
import { Input, Select } from "../../ui/Form/Input";
import { Switch } from "../../ui/Form/Switch";
import {
  describeSchedule,
  ScheduleBuilder,
} from "../../ui/ScheduleBuilder/ScheduleBuilder";
import { SkeletonTable } from "../../ui/Skeleton/Skeleton";
import { Table } from "../../ui/Table/Table";
import { useToast } from "../../ui/Toast/Toast";
import { useApp } from "../AppDetail";
import "./Jobs.css";

/**
 * Extra jobs on a web app: a command run inside the app's own image on a
 * schedule, as a one-off task. Same image, variables and database as the
 * running app; its own process and memory; stopped if it outlives its limit.
 */
export function Jobs() {
  const { app, reloadApp } = useApp();
  const toast = useToast();
  const jobs = usePoll(() => api.jobs(app.name), { deps: [app.name] });
  const anyJobs = (jobs.data ?? []).length > 0;
  const runs = usePoll(() => api.jobRuns(app.name), {
    intervalMs: 8_000,
    active: anyJobs,
    deps: [app.name, anyJobs],
  });
  const fail = (e: unknown, fallback: string) =>
    toast.fail(failure(e, fallback));

  return (
    <div className="stack stack--lg">
      {jobs.error && <ErrorNote>{jobs.error}</ErrorNote>}
      {jobs.loading && !jobs.data && <SkeletonTable rows={3} cols={4} />}
      {jobs.data && (
        <JobsPanel
          app={app}
          jobs={jobs.data}
          runs={runs.data ?? []}
          onAdd={async (input) => {
            try {
              await api.createJob(app.name, input);
              toast.notify(
                `Added ${input.name}. Redeploying ${app.name} so the schedule takes effect.`,
              );
              await Promise.all([jobs.reload(), reloadApp()]);
            } catch (e) {
              fail(e, "Could not add the job.");
              throw e;
            }
          }}
          onUpdate={async (name, patch) => {
            try {
              await api.updateJob(app.name, name, patch);
              toast.notify(
                patch.enabled === undefined
                  ? `Saved ${name}.`
                  : patch.enabled
                    ? `${name} is on.`
                    : `${name} is paused.`,
              );
              await Promise.all([jobs.reload(), reloadApp()]);
            } catch (e) {
              fail(e, "Could not save the job.");
            }
          }}
          onDelete={async (name) => {
            try {
              await api.deleteJob(app.name, name);
              toast.notify(`Removed ${name}.`);
              await Promise.all([jobs.reload(), reloadApp()]);
            } catch (e) {
              fail(e, "Could not remove the job.");
            }
          }}
          onRun={async (name) => {
            try {
              await api.runJob(app.name, name);
              toast.notify(
                `Started ${name}. It shows up under Runs in a few seconds.`,
              );
              await runs.reload();
            } catch (e) {
              fail(e, "Could not start the job.");
            }
          }}
        />
      )}
    </div>
  );
}

const LIMITS = [15, 30, 60, 180, 360];

export function limitLabel(minutes: number): string {
  if (minutes % 60 === 0)
    return minutes === 60 ? "1 hour" : `${minutes / 60} hours`;
  return `${minutes} min`;
}

/** The whole tab, pure so a story can feed it. */
export function JobsPanel({
  app,
  jobs,
  runs,
  onAdd,
  onUpdate,
  onDelete,
  onRun,
}: {
  app: App;
  jobs: CronJob[];
  runs: CronRun[];
  onAdd: (input: CronJobInput) => Promise<void>;
  onUpdate: (name: string, patch: CronJobInput) => Promise<void>;
  onDelete: (name: string) => Promise<void>;
  onRun: (name: string) => Promise<void>;
}) {
  const [busy, setBusy] = useState<string | null>(null);
  const run = async (what: string, fn: () => Promise<void>) => {
    setBusy(what);
    try {
      await fn();
    } finally {
      setBusy(null);
    }
  };
  const locked = app.status === "deleting";
  const lastRun = (name: string) => runs.find((r) => r.job === name);
  const meta = useMeta();
  const tierFlag = useFlag("reliable-tier");
  const maxJobs = app.limits.jobs;
  const up = tierFlag ? reliableLimits(meta, app) : null;

  return (
    <>
      <p className="muted small">
        A job runs a command inside this app's image on a schedule, as its own
        short-lived task: same code, variables and database as the running app,
        its own process and memory. Times are UTC. A job that outlives its time
        limit is stopped.
      </p>

      {jobs.length === 0 ? (
        <EmptyState
          compact
          title="No scheduled jobs"
          body="Add one below: a nightly report, a cleanup every hour, a sync every few minutes."
        />
      ) : (
        <Card>
          <CardHeader
            title="Jobs"
            description="Turning one off keeps it, but it stops running."
          />
          <Table>
            <thead>
              <tr>
                <th>Job</th>
                <th>Runs</th>
                <th>Command</th>
                <th>Limit</th>
                <th>Last run</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {jobs.map((j) => {
                const last = lastRun(j.name);
                return (
                  <tr key={j.name} className={j.enabled ? undefined : "is-dim"}>
                    <td className="mono is-key">{j.name}</td>
                    <td>{j.scheduleText}</td>
                    <td className="mono small jobs__cmd" title={j.command}>
                      {j.command}
                    </td>
                    <td className="small dim">
                      {limitLabel(j.timeoutMinutes)}
                    </td>
                    <td className="small">
                      {last ? (
                        <span className="row jobs__last">
                          <Chip tone={runTone[last.status]}>
                            {runLabel[last.status]}
                          </Chip>
                          <span className="dim">
                            {relativeTime(last.startedAt)}
                          </span>
                        </span>
                      ) : (
                        <span className="dim">never</span>
                      )}
                    </td>
                    <td className="jobs__actions">
                      <div className="jobs__actionbar">
                        <Switch
                          checked={j.enabled}
                          disabled={locked || busy !== null}
                          onChange={(v) =>
                            void run(`toggle:${j.name}`, () =>
                              onUpdate(j.name, { enabled: v }),
                            )
                          }
                          label={<span className="sr-only">Enabled</span>}
                        />
                        <Button
                          size="sm"
                          variant="secondary"
                          loading={busy === `run:${j.name}`}
                          disabled={
                            locked || busy !== null || !app.latestDeployment
                          }
                          onClick={() =>
                            void run(`run:${j.name}`, () => onRun(j.name))
                          }
                        >
                          Run now
                        </Button>
                        <ConfirmButton
                          label="Remove"
                          variant="danger"
                          question={`Remove ${j.name}? Its past runs stay in the list.`}
                          disabled={locked || busy !== null}
                          onConfirm={() =>
                            run(`delete:${j.name}`, () => onDelete(j.name))
                          }
                        />
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        </Card>
      )}

      <AddJob
        disabled={locked || jobs.length >= maxJobs}
        atLimit={jobs.length >= maxJobs}
        maxJobs={maxJobs}
        moreJobs={up && up.jobs > maxJobs ? up.jobs : null}
        settingsTo={`/apps/${app.name}/settings#tier`}
        onAdd={onAdd}
      />

      {runs.length > 0 && (
        <Card>
          <CardHeader
            title="Runs"
            description="The last 50, newest first. Each run's output is in Logs."
          />
          <RunsTable appName={app.name} runs={runs} />
        </Card>
      )}
    </>
  );
}

function AddJob({
  disabled,
  atLimit,
  maxJobs,
  moreJobs,
  settingsTo,
  onAdd,
}: {
  disabled: boolean;
  /** The app already has as many jobs as its tier allows. */
  atLimit?: boolean;
  maxJobs?: number;
  /** How many jobs Reliable allows, when that is more than this tier. */
  moreJobs?: number | null;
  settingsTo?: string;
  onAdd: (input: CronJobInput) => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [schedule, setSchedule] = useState("0 9 * * *");
  const [command, setCommand] = useState("");
  const [limit, setLimit] = useState(60);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const nameErr =
    name && !/^[a-z0-9][a-z0-9-]{0,19}$/.test(name)
      ? "Lowercase letters, digits and dashes, up to 20 characters."
      : null;
  const ready =
    !!name && !nameErr && !!command.trim() && !!schedule.trim() && !disabled;

  async function submit() {
    setSaving(true);
    setError(null);
    try {
      await onAdd({
        name,
        schedule,
        command: command.trim(),
        timeoutMinutes: limit,
      });
      setName("");
      setCommand("");
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Could not add the job.");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card>
      <CardHeader
        title="Add a job"
        description="Say when, say what to run. The command runs in the app's root the way your start command does."
      />
      <CardBody className="stack">
        <div className="grid-2">
          <Field
            label="Name"
            htmlFor="job-name"
            hint="Shows in the run list and the logs."
            error={nameErr ?? undefined}
          >
            <Input
              id="job-name"
              mono
              value={name}
              invalid={!!nameErr}
              onChange={(e) => setName(e.target.value.toLowerCase())}
              placeholder="nightly-report"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <Field
            label="Time limit"
            htmlFor="job-limit"
            hint="Stopped if it runs longer."
          >
            <Select
              id="job-limit"
              value={limit}
              onChange={(e) => setLimit(Number(e.target.value))}
            >
              {LIMITS.map((l) => (
                <option key={l} value={l}>
                  {limitLabel(l)}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <Field label="Runs" htmlFor="job-schedule">
          <ScheduleBuilder
            id="job-schedule"
            value={schedule}
            onChange={setSchedule}
            disabled={disabled}
          />
        </Field>
        <Field
          label="Command"
          htmlFor="job-command"
          hint="What to run, as you would type it in the repo."
        >
          <Input
            id="job-command"
            mono
            value={command}
            onChange={(e) => setCommand(e.target.value)}
            placeholder="npm run report"
            spellCheck={false}
          />
        </Field>
        {atLimit && maxJobs !== undefined && (
          <div className="stack stack--sm">
            <Notice tone="warn">
              This app has all {maxJobs} of the jobs its tier allows. Turn one off and delete it to make room for another.
            </Notice>
            {moreJobs != null && <CeilingNote to={settingsTo}>{moreJobs} jobs</CeilingNote>}
          </div>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
      </CardBody>
      <CardFooter
        note={
          atLimit
            ? `${maxJobs} of ${maxJobs} jobs used.`
            : schedule.trim()
              ? `Will run ${describeSchedule(schedule)}. Adding a job redeploys the app so the schedule takes effect.`
              : ""
        }
      >
        <Button
          variant="primary"
          onClick={() => void submit()}
          loading={saving}
          disabled={!ready}
        >
          Add job
        </Button>
      </CardFooter>
    </Card>
  );
}
