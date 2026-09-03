package store

import (
	"context"
	"os"
	"testing"
	"time"

	"runway/api/internal/domain"
)

// Runs every migration against a real Postgres and exercises the queries
// the unit tests cannot: the app read with its job join, the cron tables,
// task addresses, and audit redaction. Skipped unless RUNWAY_TEST_DATABASE_URL
// points at a scratch database (it is wiped).
func openTestStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("RUNWAY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RUNWAY_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// A second run must be a no-op.
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	return s
}

func TestIntegrationAppsAndJobs(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, "alex@fufild.com", "Alex", true)
	if err != nil {
		t.Fatal(err)
	}
	base := domain.App{
		OwnerID: u.ID, RepoID: 1, RepoFullName: "fufild/echo", InstallationID: 7, DefaultBranch: "main",
		Framework: "next", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1,
		Status: domain.AppStatusNew, Kind: domain.AppKindWeb,
	}
	web := base
	web.Name = "echo"
	if err := s.CreateApp(ctx, &web); err != nil {
		t.Fatal(err)
	}
	job := base
	job.Name, job.RepoID, job.Kind, job.Replicas, job.StartCommand = "sales-sync", 2, domain.AppKindJob, 0, "python sync.py"
	if err := s.CreateApp(ctx, &job); err != nil {
		t.Fatal(err)
	}
	if web.RulePriority == 0 || job.RulePriority != web.RulePriority+1 {
		t.Fatalf("rule priorities: %d %d", web.RulePriority, job.RulePriority)
	}

	// Before its run job exists, a job app reads back with no schedule.
	got, err := s.GetAppByName(ctx, "sales-sync")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != domain.AppKindJob || got.Job != nil || got.Replicas != 0 {
		t.Fatalf("job app before schedule: %+v", got)
	}

	run := domain.CronJob{AppID: job.ID, Name: domain.JobAppRunName, Schedule: "0 2 * * *", ScheduleExpr: "cron(0 2 * * ? *)", ScheduleText: "every day at 02:00 UTC", TimeoutMinutes: 60, Enabled: true, CreatedBy: u.Email}
	if err := s.CreateCronJob(ctx, &run); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateCronJob(ctx, &domain.CronJob{AppID: job.ID, Name: domain.JobAppRunName, Schedule: "x", ScheduleExpr: "x", ScheduleText: "x", TimeoutMinutes: 1, CreatedBy: u.Email}); err != ErrConflict {
		t.Fatalf("duplicate job: %v", err)
	}
	got, _ = s.GetAppByName(ctx, "sales-sync")
	if got.Job == nil || got.Job.ScheduleText != "every day at 02:00 UTC" || got.Job.TimeoutMinutes != 60 || !got.Job.Enabled {
		t.Fatalf("job app with schedule: %+v", got.Job)
	}
	// The web app is unaffected by the join.
	all, err := s.ListApps(ctx, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("list apps: %d %v", len(all), err)
	}
	for _, a := range all {
		if a.Name == "echo" && (a.Kind != domain.AppKindWeb || a.Job != nil) {
			t.Fatalf("web app carries a job: %+v", a)
		}
	}

	// Extra jobs on the web app, updates, listing, delete.
	nightly := domain.CronJob{AppID: web.ID, Name: "nightly", Schedule: "0 3 * * *", ScheduleExpr: "cron(0 3 * * ? *)", ScheduleText: "every day at 03:00 UTC", Command: "npm run report", TimeoutMinutes: 30, Enabled: true, CreatedBy: u.Email}
	if err := s.CreateCronJob(ctx, &nightly); err != nil {
		t.Fatal(err)
	}
	nightly.Enabled = false
	if err := s.UpdateCronJob(ctx, nightly); err != nil {
		t.Fatal(err)
	}
	jobs, _ := s.ListCronJobs(ctx, web.ID)
	if len(jobs) != 1 || jobs[0].Enabled {
		t.Fatalf("web jobs: %+v", jobs)
	}
	if all, _ := s.ListCronJobs(ctx, ""); len(all) != 2 {
		t.Fatalf("all jobs: %d", len(all))
	}
	if err := s.DeleteCronJob(ctx, web.ID, "missing"); err != ErrNotFound {
		t.Fatalf("delete missing: %v", err)
	}

	// Runs: manual insert first, watcher upsert later keeps trigger and never downgrades timed_out.
	arn := "arn:aws:ecs:us-east-1:1:task/runway-sandbox/abcdef0123456789abcdef0123456789"
	if err := s.UpsertCronRun(ctx, domain.CronRun{TaskARN: arn, AppID: job.ID, JobName: "run", Trigger: "manual", TriggeredBy: u.Email, Status: domain.CronRunRunning, StartedAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	stopped := time.Now()
	if err := s.UpsertCronRun(ctx, domain.CronRun{TaskARN: arn, AppID: job.ID, JobName: "run", Trigger: "schedule", TriggeredBy: "scheduler", Status: domain.CronRunTimedOut, Reason: "runway: exceeded", StartedAt: time.Now(), StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}
	code := 0
	if err := s.UpsertCronRun(ctx, domain.CronRun{TaskARN: arn, AppID: job.ID, JobName: "run", Trigger: "schedule", TriggeredBy: "scheduler", Status: domain.CronRunSucceeded, ExitCode: &code, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	runs, err := s.ListCronRuns(ctx, job.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs: %v %v", runs, err)
	}
	r := runs[0]
	if r.Trigger != "manual" || r.Status != domain.CronRunTimedOut || r.ExitCode == nil || *r.ExitCode != 0 || r.StoppedAt == nil || r.TaskID() != "abcdef0123456789abcdef0123456789" {
		t.Fatalf("run merge: %+v", r)
	}
	if err := s.PruneCronRuns(ctx, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}

	// Task addresses.
	if err := s.RecordTaskIPs(ctx, []TaskSighting{{AppID: web.ID, IP: "10.50.1.2", TaskARN: "t1"}, {AppID: web.ID, IP: "10.50.1.2", TaskARN: "t1"}, {AppID: job.ID, IP: "10.50.9.9", TaskARN: "t2"}}); err != nil {
		t.Fatal(err)
	}
	ips, _ := s.TaskIPsSince(ctx, web.ID, time.Now().Add(-time.Hour))
	if len(ips) != 1 || ips[0] != "10.50.1.2" {
		t.Fatalf("task ips: %v", ips)
	}
	if err := s.PruneTaskIPs(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}

	// Audit redaction leaves the hash and marks the row.
	if err := s.Audit(ctx, domain.AuditEvent{ActorEmail: u.Email, Action: "db.query", AppID: web.ID, AppName: web.Name, Detail: map[string]any{"sql": "select 1", "sqlSha256": "abc", "write": false}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RedactAuditSQL(ctx, 0); err != nil || n != 1 {
		t.Fatalf("redact: %d %v", n, err)
	}
	if n, _ := s.RedactAuditSQL(ctx, 0); n != 0 {
		t.Fatalf("redact again: %d", n)
	}
	events, _ := s.ListAudit(ctx, web.ID, 10)
	if len(events) != 1 || events[0].Detail["sql"] != nil || events[0].Detail["sqlRedacted"] != true || events[0].Detail["sqlSha256"] != "abc" {
		t.Fatalf("audit after redact: %+v", events)
	}

	// Deleting the job app cascades its job and runs.
	if err := s.DeleteApp(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.ListCronJobs(ctx, ""); len(all) != 1 {
		t.Fatalf("jobs after cascade: %d", len(all))
	}
}

// The scan's findings round-trip through the deployment row, and the
// admins' allow list upserts and removes by id.
func TestIntegrationScanFindingsAndAllowlist(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, "alex@fufild.com", "Alex", true)
	if err != nil {
		t.Fatal(err)
	}
	app := domain.App{
		Name: "scanned", OwnerID: u.ID, RepoID: 3, RepoFullName: "fufild/scanned", InstallationID: 7, DefaultBranch: "main",
		Framework: "next", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1,
		Status: domain.AppStatusNew, Kind: domain.AppKindWeb,
	}
	if err := s.CreateApp(ctx, &app); err != nil {
		t.Fatal(err)
	}
	d := domain.Deployment{AppID: app.ID, CommitSHA: "abc", Trigger: domain.TriggerPush, TriggeredBy: "github", BuildStatus: domain.PhasePending, RolloutStatus: domain.PhasePending}
	if err := s.CreateDeployment(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetDeployment(ctx, app.ID, d.Number); len(got.ScanFindings) != 0 {
		t.Fatalf("new deployment carries findings: %+v", got.ScanFindings)
	}
	f := false
	d.BuildStatus, d.ScanPassed = domain.PhaseFailed, &f
	d.ScanFindings = []domain.ScanFinding{
		{Kind: "vuln", ID: "CVE-2023-44270", Package: "postcss", Path: "workspace/node_modules/postcss/package.json", Type: "node-pkg", Class: "lang-pkgs", Installed: "8.4.30", Fixed: "8.4.31", Severity: "HIGH", Title: "PostCSS", URL: "https://avd.aquasec.com/nvd/cve-2023-44270"},
		{Kind: "secret", ID: "aws-access-key-id", Path: "workspace/.env", Type: "secret", Class: "secret", Severity: "CRITICAL", Title: "AWS Access Key ID", Line: 3},
	}
	if err := s.UpdateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDeployment(ctx, app.ID, d.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ScanFindings) != 2 || got.ScanFindings[0].ID != "CVE-2023-44270" || got.ScanFindings[1].Line != 3 || got.ScanPassed == nil || *got.ScanPassed {
		t.Fatalf("findings did not round-trip: %+v", got)
	}
	// Clearing them writes NULL, not "[]".
	d.ScanFindings = nil
	if err := s.UpdateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetDeployment(ctx, app.ID, d.Number); len(got.ScanFindings) != 0 {
		t.Fatalf("findings should clear: %+v", got.ScanFindings)
	}

	if err := s.AddScanAllow(ctx, "CVE-2023-44270", "first note", u.Email); err != nil {
		t.Fatal(err)
	}
	if err := s.AddScanAllow(ctx, "CVE-2023-44270", "second note", "other@fufild.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddScanAllow(ctx, "GHSA-hrxh-6v49-42gf", "", u.Email); err != nil {
		t.Fatal(err)
	}
	rules, err := s.ListScanAllowlist(ctx)
	if err != nil || len(rules) != 2 {
		t.Fatalf("list: %v %+v", err, rules)
	}
	for _, r := range rules {
		if r.ID == "CVE-2023-44270" && (r.Note != "second note" || r.AddedBy != "other@fufild.com") {
			t.Fatalf("upsert should keep the newest note: %+v", r)
		}
	}
	if err := s.RemoveScanAllow(ctx, "CVE-2023-44270"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveScanAllow(ctx, "CVE-2023-44270"); err != ErrNotFound {
		t.Fatalf("second remove: %v", err)
	}
	if err := s.Audit(ctx, domain.AuditEvent{ActorEmail: u.Email, Action: "allowlist.request", Detail: map[string]any{"repo": "fufild/portal"}}); err != nil {
		t.Fatal(err)
	}
	evs, err := s.ListAuditByAction(ctx, "allowlist.request", 10)
	if err != nil || len(evs) != 1 || evs[0].Detail["repo"] != "fufild/portal" {
		t.Fatalf("audit by action: %v %+v", err, evs)
	}
}
