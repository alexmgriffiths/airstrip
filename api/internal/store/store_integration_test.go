package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"airstrip/api/internal/domain"
)

// Runs every migration against a real Postgres and exercises the queries
// the unit tests cannot: the app read with its job join, the cron tables,
// task addresses, audit redaction, and the workspace model. Skipped unless
// AIRSTRIP_TEST_DATABASE_URL points at a scratch database (it is wiped).
func openTestStore(t *testing.T) *Store {
	t.Helper()
	s := openBareStore(t)
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// A second run must be a no-op.
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
	return s
}

// openBareStore wipes the schema and returns a store with no migrations applied.
func openBareStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("AIRSTRIP_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("AIRSTRIP_TEST_DATABASE_URL not set")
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
	return s
}

// signIn upserts a GitHub user and gives them a workspace of their own,
// the way the sign-in flow does. Returns the user with WorkspaceID set.
func signIn(t *testing.T, s *Store, login string, operator bool) domain.User {
	t.Helper()
	ctx := context.Background()
	u, err := s.UpsertGitHubUser(ctx, GitHubProfile{ID: int64(len(login)*1000 + int(login[0])), Login: login, Email: login + "@example.com", Name: login}, operator)
	if err != nil {
		t.Fatal(err)
	}
	ws := domain.Workspace{Slug: domain.WorkspaceSlug(login), Name: login}
	if err := s.CreateWorkspace(ctx, &ws, u.ID); err != nil {
		t.Fatal(err)
	}
	u.WorkspaceID, u.Role, u.CurrentWorkspaceID = ws.ID, domain.RoleOwner, ws.ID
	return u
}

func TestIntegrationAppsAndJobs(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "alex", true)
	base := domain.App{
		WorkspaceID: u.WorkspaceID, OwnerID: u.ID, RepoID: 1, RepoFullName: "acme/echo", InstallationID: 7, DefaultBranch: "main",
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
	got, err := s.GetAppByName(ctx, u.WorkspaceID, "sales-sync")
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
	got, _ = s.GetAppByName(ctx, u.WorkspaceID, "sales-sync")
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
	arn := "arn:aws:ecs:us-east-1:1:task/airstrip-sandbox/abcdef0123456789abcdef0123456789"
	if err := s.UpsertCronRun(ctx, domain.CronRun{TaskARN: arn, AppID: job.ID, JobName: "run", Trigger: "manual", TriggeredBy: u.Email, Status: domain.CronRunRunning, StartedAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	stopped := time.Now()
	if err := s.UpsertCronRun(ctx, domain.CronRun{TaskARN: arn, AppID: job.ID, JobName: "run", Trigger: "schedule", TriggeredBy: "scheduler", Status: domain.CronRunTimedOut, Reason: "timed out: exceeded", StartedAt: time.Now(), StoppedAt: &stopped}); err != nil {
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
	if err := s.Audit(ctx, domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorEmail: u.Email, Action: "db.query", AppID: web.ID, AppName: web.Name, Detail: map[string]any{"sql": "select 1", "sqlSha256": "abc", "write": false}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RedactAuditSQL(ctx, 0); err != nil || n != 1 {
		t.Fatalf("redact: %d %v", n, err)
	}
	if n, _ := s.RedactAuditSQL(ctx, 0); n != 0 {
		t.Fatalf("redact again: %d", n)
	}
	events, _ := s.ListAudit(ctx, u.WorkspaceID, web.ID, 10)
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

// The scan's findings round-trip through the deployment row.
func TestIntegrationScanFindings(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "alex", true)
	app := domain.App{
		WorkspaceID: u.WorkspaceID, Name: "scanned", OwnerID: u.ID, RepoID: 3, RepoFullName: "acme/scanned", InstallationID: 7, DefaultBranch: "main",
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

	if err := s.Audit(ctx, domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorEmail: u.Email, Action: "app.delete", Detail: map[string]any{"repo": "acme/portal"}}); err != nil {
		t.Fatal(err)
	}
	evs, err := s.ListAuditByAction(ctx, u.WorkspaceID, "app.delete", 10)
	if err != nil || len(evs) != 1 || evs[0].Detail["repo"] != "acme/portal" {
		t.Fatalf("audit by action: %v %+v", err, evs)
	}
	if evs, _ := s.ListAuditByAction(ctx, "some-other-workspace", "app.delete", 10); len(evs) != 0 {
		t.Fatalf("audit by action leaks across workspaces: %+v", evs)
	}
}

// The database guard's columns on apps and its incident log: state with a
// timer and a reason, read-only, size, counting by kind and window, pruning,
// and the cascade when the app goes.
func TestIntegrationDatabaseGuard(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "alex", true)
	app := domain.App{
		WorkspaceID: u.WorkspaceID, Name: "guarded", OwnerID: u.ID, RepoID: 4, RepoFullName: "acme/guarded", InstallationID: 7, DefaultBranch: "main",
		Framework: "next", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1,
		Status: domain.AppStatusNew, Kind: domain.AppKindWeb, HasDatabase: true,
	}
	if err := s.CreateApp(ctx, &app); err != nil {
		t.Fatal(err)
	}
	if app.DBState != domain.DBStateOK || app.DBStateUntil != nil || app.DBReadOnly || app.DBSizeBytes != 0 || app.DBMeasuredAt != nil {
		t.Fatalf("new app guard defaults: %+v", app)
	}

	until := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	if err := s.SetAppDBState(ctx, app.ID, "cooldown", &until, "Cooling down until 15:21 UTC."); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAppDBReadOnly(ctx, app.ID, true); err != nil {
		t.Fatal(err)
	}
	measured := time.Now().Truncate(time.Microsecond)
	if err := s.SetAppDBSize(ctx, app.ID, 3<<30, measured); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAppByName(ctx, u.WorkspaceID, "guarded")
	if err != nil {
		t.Fatal(err)
	}
	if got.DBState != domain.DBStateCooldown || got.DBStateUntil == nil || !got.DBStateUntil.Equal(until) || got.DBStateReason != "Cooling down until 15:21 UTC." ||
		!got.DBReadOnly || got.DBSizeBytes != 3<<30 || got.DBMeasuredAt == nil || !got.DBMeasuredAt.Equal(measured) {
		t.Fatalf("guard columns: %+v", got)
	}
	if err := s.SetAppDBState(ctx, app.ID, "ok", nil, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetAppByName(ctx, u.WorkspaceID, "guarded"); got.DBState != domain.DBStateOK || got.DBStateUntil != nil || got.DBStateReason != "" {
		t.Fatalf("back to ok: %+v", got)
	}
	if err := s.SetAppDBState(ctx, app.ID, "bogus", nil, ""); err == nil {
		t.Fatal("an unknown state should be refused by the check constraint")
	}

	// Incidents: counted by kind (or any kind) inside a window.
	for _, k := range []string{"notice", "notice", "cooldown"} {
		if err := s.AddDBIncident(ctx, app.ID, k, map[string]any{"activeShare": 0.45}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDBIncident(ctx, app.ID, "size_warning", nil); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-time.Minute)
	if n, err := s.CountDBIncidents(ctx, app.ID, "notice", since); err != nil || n != 2 {
		t.Fatalf("notices: %d %v", n, err)
	}
	if n, _ := s.CountDBIncidents(ctx, app.ID, "cooldown", since); n != 1 {
		t.Fatalf("cooldowns: %d", n)
	}
	if n, _ := s.CountDBIncidents(ctx, app.ID, "", since); n != 4 {
		t.Fatalf("all kinds: %d", n)
	}
	if n, _ := s.CountDBIncidents(ctx, app.ID, "notice", time.Now().Add(time.Minute)); n != 0 {
		t.Fatalf("future window: %d", n)
	}
	if n, _ := s.CountDBIncidents(ctx, "nobody", "", since); n != 0 {
		t.Fatalf("other app: %d", n)
	}
	// Pruning keeps what is inside the retention window.
	if err := s.PruneDBIncidents(ctx, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountDBIncidents(ctx, app.ID, "", since); n != 4 {
		t.Fatalf("after retention prune: %d", n)
	}
	if err := s.PruneDBIncidents(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountDBIncidents(ctx, app.ID, "", since); n != 0 {
		t.Fatalf("after full prune: %d", n)
	}
	// Deleting the app takes its incidents with it.
	if err := s.AddDBIncident(ctx, app.ID, "notice", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteApp(ctx, app.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountDBIncidents(ctx, app.ID, "", since); n != 0 {
		t.Fatalf("after cascade: %d", n)
	}
	if err := s.AddDBIncident(ctx, "missing", "notice", nil); err == nil {
		t.Fatal("an incident for an unknown app should be refused")
	}
}

// Workspaces: slugs, memberships and roles, apps scoped by workspace with
// names unique per workspace and slugs unique everywhere, the audit trail
// scoped the same way, and the operator listing.
func TestIntegrationWorkspaces(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	alice := signIn(t, s, "alice", true)
	bob := signIn(t, s, "bob", false)
	if alice.WorkspaceID == bob.WorkspaceID {
		t.Fatal("each sign-in gets a workspace of their own")
	}
	if u, _ := s.GetUser(ctx, alice.ID); !u.Operator || u.CurrentWorkspaceID != alice.WorkspaceID || u.Login != "alice" {
		t.Fatalf("alice after sign-in: %+v", u)
	}
	// A repeat sign-in keeps the row, refreshes the profile, never drops operator.
	again, err := s.UpsertGitHubUser(ctx, GitHubProfile{ID: alice.GitHubID, Login: "alice", Email: "alice@example.com", Name: "Alice A", AvatarURL: "https://x/a.png"}, false)
	if err != nil || again.ID != alice.ID || !again.Operator || again.Name != "Alice A" || again.AvatarURL != "https://x/a.png" {
		t.Fatalf("repeat sign-in: %v %+v", err, again)
	}
	// A pre-GitHub row (no github id) is claimed by email.
	if _, err := s.pool.Exec(ctx, `INSERT INTO users (id, email, name) VALUES ('legacy', 'Carol@Example.com', 'Carol')`); err != nil {
		t.Fatal(err)
	}
	carol, err := s.UpsertGitHubUser(ctx, GitHubProfile{ID: 777, Login: "carol", Email: "carol@example.com", Name: "Carol"}, false)
	if err != nil || carol.ID != "legacy" || carol.GitHubID != 777 {
		t.Fatalf("legacy row claimed: %v %+v", err, carol)
	}

	// Slugs dedupe: a second "alice" workspace becomes alice-2.
	second := domain.Workspace{Slug: "alice", Name: "Alice again"}
	if err := s.CreateWorkspace(ctx, &second, alice.ID); err != nil || second.Slug != "alice-2" {
		t.Fatalf("dedupe: %v %+v", err, second)
	}
	if u, _ := s.GetUser(ctx, alice.ID); u.CurrentWorkspaceID != second.ID {
		t.Fatal("creating a workspace switches into it")
	}
	if err := s.SetCurrentWorkspace(ctx, alice.ID, alice.WorkspaceID); err != nil {
		t.Fatal(err)
	}

	// Members and roles.
	if err := s.AddMember(ctx, alice.WorkspaceID, bob.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	members, _ := s.ListMembers(ctx, alice.WorkspaceID)
	if len(members) != 2 || members[0].UserID != alice.ID || members[0].Role != domain.RoleOwner || members[1].Login != "bob" || members[1].Role != domain.RoleMember {
		t.Fatalf("members: %+v", members)
	}
	if err := s.SetMemberRole(ctx, alice.WorkspaceID, bob.ID, domain.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.GetMembership(ctx, alice.WorkspaceID, bob.ID); m.Role != domain.RoleAdmin {
		t.Fatalf("role change: %+v", m)
	}
	if _, err := s.GetMembership(ctx, alice.WorkspaceID, "nobody"); err != ErrNotFound {
		t.Fatalf("unknown member: %v", err)
	}
	if n, _ := s.CountOwners(ctx, alice.WorkspaceID); n != 1 {
		t.Fatalf("owners: %d", n)
	}
	list, _ := s.ListWorkspacesForUser(ctx, bob.ID)
	if len(list) != 2 || list[0].ID != bob.WorkspaceID || list[0].Role != domain.RoleOwner || list[1].ID != alice.WorkspaceID || list[1].Role != domain.RoleAdmin {
		t.Fatalf("bob's workspaces: %+v", list)
	}

	// Apps: the same name in two workspaces, never the same slug.
	mk := func(ws, owner, name string, repo int64) domain.App {
		a := domain.App{WorkspaceID: ws, Name: name, OwnerID: owner, RepoID: repo, RepoFullName: "acme/" + name, InstallationID: 7, DefaultBranch: "main",
			Framework: "next", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
		if err := s.CreateApp(ctx, &a); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return a
	}
	a1 := mk(alice.WorkspaceID, alice.ID, "api", 10)
	b1 := mk(bob.WorkspaceID, bob.ID, "api", 10)
	if a1.Slug == b1.Slug || !strings.HasPrefix(a1.Slug, "api-") || len(a1.Slug) != 8 {
		t.Fatalf("slugs: %q %q", a1.Slug, b1.Slug)
	}
	shape := func(ws, name string, repo int64) domain.App {
		return domain.App{WorkspaceID: ws, Name: name, OwnerID: alice.ID, RepoID: repo, RepoFullName: "acme/" + name, InstallationID: 7, DefaultBranch: "main",
			Framework: "next", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	}
	dup := shape(alice.WorkspaceID, "api", 11)
	if err := s.CreateApp(ctx, &dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("same name in one workspace: %v", err)
	}
	dupRepo := shape(alice.WorkspaceID, "api-two", 10)
	if err := s.CreateApp(ctx, &dupRepo); !errors.Is(err, ErrConflict) {
		t.Fatalf("same repo in one workspace: %v", err)
	}
	dupSlug := shape(alice.WorkspaceID, "api-three", 12)
	dupSlug.Slug = b1.Slug
	if err := s.CreateApp(ctx, &dupSlug); !errors.Is(err, ErrSlugTaken) {
		t.Fatalf("taken slug: %v", err)
	}
	if got, err := s.GetAppByName(ctx, alice.WorkspaceID, "api"); err != nil || got.ID != a1.ID {
		t.Fatalf("by name in workspace: %v %+v", err, got)
	}
	if _, err := s.GetAppByName(ctx, "some-other-workspace", "api"); err != ErrNotFound {
		t.Fatalf("by name outside the workspace: %v", err)
	}
	if got, err := s.GetAppBySlug(ctx, b1.Slug); err != nil || got.ID != b1.ID {
		t.Fatalf("by slug: %v %+v", err, got)
	}
	if byRepo, _ := s.ListAppsByRepoID(ctx, 10); len(byRepo) != 2 {
		t.Fatalf("by repo across workspaces: %d", len(byRepo))
	}
	if mine, _ := s.ListApps(ctx, bob.WorkspaceID); len(mine) != 1 || mine[0].ID != b1.ID {
		t.Fatalf("list by workspace: %+v", mine)
	}
	if all, _ := s.ListApps(ctx, ""); len(all) != 2 {
		t.Fatalf("list all: %d", len(all))
	}

	// The audit trail is per workspace.
	_ = s.Audit(ctx, domain.AuditEvent{WorkspaceID: alice.WorkspaceID, ActorEmail: alice.Email, Action: "app.create", AppID: a1.ID, AppName: a1.Name})
	_ = s.Audit(ctx, domain.AuditEvent{WorkspaceID: bob.WorkspaceID, ActorEmail: bob.Email, Action: "app.create", AppID: b1.ID, AppName: b1.Name})
	_ = s.Audit(ctx, domain.AuditEvent{ActorEmail: alice.Email, Action: "user.operator"})
	if evs, _ := s.ListAudit(ctx, alice.WorkspaceID, "", 10); len(evs) != 1 || evs[0].AppName != "api" || evs[0].WorkspaceID != alice.WorkspaceID {
		t.Fatalf("alice's audit: %+v", evs)
	}
	if evs, _ := s.ListAudit(ctx, "", "", 10); len(evs) != 3 {
		t.Fatalf("operator audit: %+v", evs)
	}

	// The operator listing counts members and apps.
	all, err := s.ListWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string][2]int{}
	for _, w := range all {
		counts[w.ID] = [2]int{w.Members, w.Apps}
	}
	if counts[alice.WorkspaceID] != [2]int{2, 1} || counts[bob.WorkspaceID] != [2]int{1, 1} || len(all) != 3 {
		t.Fatalf("workspace counts: %+v", counts)
	}

	// Removing a member points them at another workspace; the cascade on
	// workspace delete takes their memberships with it.
	if err := s.SetCurrentWorkspace(ctx, bob.ID, alice.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveMember(ctx, alice.WorkspaceID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.GetUser(ctx, bob.ID); u.CurrentWorkspaceID != bob.WorkspaceID {
		t.Fatalf("bob's current workspace after removal: %+v", u)
	}
	if _, err := s.RemoveMember(ctx, alice.WorkspaceID, bob.ID); err != ErrNotFound {
		t.Fatalf("second removal: %v", err)
	}
	if err := s.SetUserOperator(ctx, bob.ID, true); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.GetUser(ctx, bob.ID); !u.Operator {
		t.Fatal("operator flag")
	}
}

// Invitations: created with a hashed token, listed while open, accepted
// once by the right person, never twice, never after expiry.
func TestIntegrationInvites(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	alice := signIn(t, s, "alice", false)
	bob := signIn(t, s, "bob", false)

	token, hash := NewInviteToken()
	inv := domain.Invite{WorkspaceID: alice.WorkspaceID, Email: "Bob@Example.com", Role: domain.RoleAdmin, InvitedBy: alice.Email}
	if err := s.CreateInvite(ctx, &inv, hash); err != nil {
		t.Fatal(err)
	}
	if inv.Email != "bob@example.com" || inv.ExpiresAt.Before(time.Now().Add(6*24*time.Hour)) {
		t.Fatalf("invite: %+v", inv)
	}
	var stored string
	if err := s.pool.QueryRow(ctx, `SELECT token_hash FROM invites WHERE id = $1`, inv.ID).Scan(&stored); err != nil || stored == token || stored != HashInviteToken(token) {
		t.Fatalf("only the hash is stored: %q", stored)
	}
	if got, err := s.GetInviteByToken(ctx, token); err != nil || got.ID != inv.ID {
		t.Fatalf("by token: %v %+v", err, got)
	}
	if _, err := s.GetInviteByToken(ctx, "not-a-token"); err != ErrNotFound {
		t.Fatalf("unknown token: %v", err)
	}
	if open, _ := s.ListInvites(ctx, alice.WorkspaceID); len(open) != 1 {
		t.Fatalf("open invites: %+v", open)
	}

	m, err := s.AcceptInvite(ctx, inv.ID, bob.ID)
	if err != nil || m.Role != domain.RoleAdmin || m.WorkspaceID != alice.WorkspaceID {
		t.Fatalf("accept: %v %+v", err, m)
	}
	if u, _ := s.GetUser(ctx, bob.ID); u.CurrentWorkspaceID != alice.WorkspaceID {
		t.Fatal("accepting switches into the workspace")
	}
	if _, err := s.AcceptInvite(ctx, inv.ID, bob.ID); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("second accept: %v", err)
	}
	if open, _ := s.ListInvites(ctx, alice.WorkspaceID); len(open) != 0 {
		t.Fatal("an accepted invite is not open")
	}

	// An invite for someone who is already an owner never demotes them.
	_, hash2 := NewInviteToken()
	demote := domain.Invite{WorkspaceID: alice.WorkspaceID, Email: alice.Email, Role: domain.RoleMember, InvitedBy: bob.Email}
	if err := s.CreateInvite(ctx, &demote, hash2); err != nil {
		t.Fatal(err)
	}
	if m, err := s.AcceptInvite(ctx, demote.ID, alice.ID); err != nil || m.Role != domain.RoleOwner {
		t.Fatalf("owner accepting a member invite: %v %+v", err, m)
	}

	// Expired: listed nowhere, cannot be accepted, can be deleted.
	_, hash3 := NewInviteToken()
	old := domain.Invite{WorkspaceID: alice.WorkspaceID, Email: "late@example.com", Role: domain.RoleMember, InvitedBy: alice.Email, ExpiresAt: time.Now().Add(-time.Hour)}
	if err := s.CreateInvite(ctx, &old, hash3); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.ListInvites(ctx, alice.WorkspaceID); len(open) != 0 {
		t.Fatalf("expired invite listed: %+v", open)
	}
	if _, err := s.AcceptInvite(ctx, old.ID, bob.ID); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("accept expired: %v", err)
	}
	if err := s.DeleteInvite(ctx, alice.WorkspaceID, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteInvite(ctx, bob.WorkspaceID, inv.ID); err != ErrNotFound {
		t.Fatalf("deleting another workspace's invite: %v", err)
	}
}

// The workspaces migration against a database in the shape the platform
// had before it: users with roles, apps named globally, and a flat audit
// trail. Everything lands in one "default" workspace, admins run it, and
// the apps keep their names as slugs. The repository allowlist that shape
// carried is dropped on the way through.
func TestIntegrationWorkspaceBackfill(t *testing.T) {
	s := openBareStore(t)
	ctx := context.Background()
	if err := s.migrateUpTo(ctx, "0014_database_guard.sql"); err != nil {
		t.Fatalf("migrate to 0014: %v", err)
	}
	// Old-shape rows.
	for _, q := range []string{
		`INSERT INTO users (id, email, name, role, created_at) VALUES ('u-admin1', 'first@example.com', 'First', 'admin', now() - interval '3 days')`,
		`INSERT INTO users (id, email, name, role, created_at) VALUES ('u-admin2', 'second@example.com', 'Second', 'admin', now() - interval '2 days')`,
		`INSERT INTO users (id, email, name, role, created_at) VALUES ('u-member', 'member@example.com', 'Member', 'member', now() - interval '1 day')`,
		`INSERT INTO apps (id, name, owner_id, repo_id, repo_full_name, installation_id, builder, rule_priority) VALUES ('a1', 'echo', 'u-member', 1, 'acme/echo', 7, 'buildpacks', 100)`,
		`INSERT INTO apps (id, name, owner_id, repo_id, repo_full_name, installation_id, builder, rule_priority) VALUES ('a2', 'portal', 'u-admin1', 2, 'acme/portal', 7, 'static', 101)`,
		`INSERT INTO repo_allowlist (pattern, note, added_by) VALUES ('acme/*', 'everything', 'first@example.com')`,
		`INSERT INTO scan_allowlist (id, note, added_by) VALUES ('CVE-2023-44270', 'transitive', 'first@example.com')`,
		`INSERT INTO audit_log (actor_email, action, app_id, app_name) VALUES ('member@example.com', 'app.create', 'a1', 'echo')`,
		`INSERT INTO audit_log (actor_email, action) VALUES ('first@example.com', 'scan.allow')`,
		`INSERT INTO audit_log (actor_email, action) VALUES ('first@example.com', 'scan.unallow')`,
	} {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ws, err := s.GetWorkspaceBySlug(ctx, "default")
	if err != nil || ws.Name != "Default" || ws.CreatedBy != "u-admin1" {
		t.Fatalf("default workspace: %v %+v", err, ws)
	}
	members, _ := s.ListMembers(ctx, ws.ID)
	roles := map[string]domain.WorkspaceRole{}
	for _, m := range members {
		roles[m.UserID] = m.Role
	}
	if roles["u-admin1"] != domain.RoleOwner || roles["u-admin2"] != domain.RoleAdmin || roles["u-member"] != domain.RoleMember {
		t.Fatalf("backfilled roles: %+v", roles)
	}
	for id, want := range map[string]bool{"u-admin1": true, "u-admin2": true, "u-member": false} {
		u, err := s.GetUser(ctx, id)
		if err != nil || u.Operator != want || u.CurrentWorkspaceID != ws.ID {
			t.Fatalf("user %s: %v %+v", id, err, u)
		}
	}
	echo, err := s.GetAppByName(ctx, ws.ID, "echo")
	if err != nil || echo.Slug != "echo" || echo.WorkspaceID != ws.ID {
		t.Fatalf("echo after backfill: %v %+v", err, echo)
	}
	if portal, _ := s.GetAppBySlug(ctx, "portal"); portal.ID != "a2" {
		t.Fatalf("portal by slug: %+v", portal)
	}
	for _, table := range []string{"repo_allowlist", "scan_allowlist"} {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = $1)`, table).Scan(&exists); err != nil || exists {
			t.Fatalf("%s should be dropped: %v %v", table, err, exists)
		}
	}
	// The allow lists' audit trails go with them; everything else stays.
	if evs, _ := s.ListAudit(ctx, ws.ID, "", 10); len(evs) != 1 || evs[0].AppName != "echo" {
		t.Fatalf("audit after backfill: %+v", evs)
	}
	// The old role column is gone; the new constraints hold.
	var hasRole bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'users' AND column_name = 'role')`).Scan(&hasRole); err != nil || hasRole {
		t.Fatalf("users.role should be dropped: %v %v", hasRole, err)
	}
	// A new app can reuse the name "echo" in another workspace but not this one.
	other := domain.Workspace{Slug: "other", Name: "Other"}
	if err := s.CreateWorkspace(ctx, &other, "u-member"); err != nil {
		t.Fatal(err)
	}
	shape := func(ws string, repo int64) domain.App {
		return domain.App{WorkspaceID: ws, Name: "echo", OwnerID: "u-member", RepoID: repo, RepoFullName: "acme/echo", InstallationID: 7, DefaultBranch: "main",
			Framework: "next", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	}
	a := shape(other.ID, 1)
	if err := s.CreateApp(ctx, &a); err != nil || a.Slug == "echo" {
		t.Fatalf("same name in another workspace: %v %+v", err, a)
	}
	b := shape(ws.ID, 3)
	if err := s.CreateApp(ctx, &b); !errors.Is(err, ErrConflict) {
		t.Fatalf("same name in the same workspace: %v", err)
	}
}

// The per-workspace scan policy: the defaults every row starts on, the
// setter, validation, and the two columns a blocked deployment carries.
func TestIntegrationScanPolicy(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "polly", false)

	ws, err := s.GetWorkspace(ctx, u.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if ws.ScanVulnerabilities != domain.PolicyWarn || ws.ScanSecrets != domain.PolicyBlock {
		t.Fatalf("defaults should be warn/block: %+v", ws)
	}
	if err := s.SetWorkspaceScanPolicy(ctx, ws.ID, domain.PolicyBlock, domain.PolicyWarn); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetWorkspaceBySlug(ctx, ws.Slug); got.ScanVulnerabilities != domain.PolicyBlock || got.ScanSecrets != domain.PolicyWarn {
		t.Fatalf("policy did not round-trip: %+v", got)
	}
	// Every listing carries it too.
	list, err := s.ListWorkspacesForUser(ctx, u.ID)
	if err != nil || len(list) != 1 || list[0].ScanVulnerabilities != domain.PolicyBlock {
		t.Fatalf("list for user: %+v %v", list, err)
	}
	all, err := s.ListWorkspaces(ctx)
	if err != nil || len(all) != 1 || all[0].ScanSecrets != domain.PolicyWarn {
		t.Fatalf("list all: %+v %v", all, err)
	}
	// Anything that is not warn or block is refused before it reaches the
	// column's own constraint.
	if err := s.SetWorkspaceScanPolicy(ctx, ws.ID, "off", domain.PolicyBlock); !errors.Is(err, ErrConflict) {
		t.Fatalf("bad policy: %v", err)
	}
	if err := s.SetWorkspaceScanPolicy(ctx, "nope", domain.PolicyWarn, domain.PolicyBlock); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace: %v", err)
	}

	app := domain.App{
		WorkspaceID: u.WorkspaceID, Name: "policed", OwnerID: u.ID, RepoID: 11, RepoFullName: "acme/policed", InstallationID: 7, DefaultBranch: "main",
		Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1,
		Status: domain.AppStatusNew, Kind: domain.AppKindWeb,
	}
	if err := s.CreateApp(ctx, &app); err != nil {
		t.Fatal(err)
	}
	// A new deployment blocks on nothing and overrides nothing.
	d := domain.Deployment{AppID: app.ID, CommitSHA: "abc", Trigger: domain.TriggerPush, TriggeredBy: "github", BuildStatus: domain.PhasePending, RolloutStatus: domain.PhasePending}
	if err := s.CreateDeployment(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if d.ScanBlocked != "" || len(d.ScanWarnOnly) != 0 {
		t.Fatalf("new deployment: %+v", d)
	}
	// The worker records which class stopped it.
	d.ScanBlocked = domain.ScanSecrets
	if err := s.UpdateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetDeployment(ctx, app.ID, d.Number); got.ScanBlocked != domain.ScanSecrets {
		t.Fatalf("scan_blocked did not round-trip: %+v", got)
	}
	now := time.Now()
	d.BuildStatus, d.RolloutStatus, d.FinishedAt = domain.PhaseFailed, domain.PhaseSkipped, &now
	if err := s.UpdateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	// An override carries its demoted classes from creation, so a restart
	// between the insert and the build does not lose them.
	o := domain.Deployment{AppID: app.ID, CommitSHA: "abc", Trigger: domain.TriggerManual, TriggeredBy: "polly@example.com",
		BuildStatus: domain.PhasePending, RolloutStatus: domain.PhasePending, ScanWarnOnly: []domain.ScanClass{domain.ScanSecrets}}
	if err := s.CreateDeployment(ctx, &o); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDeployment(ctx, app.ID, o.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ScanWarnOnly) != 1 || got.ScanWarnOnly[0] != domain.ScanSecrets || got.ScanBlocked != "" {
		t.Fatalf("scan_warn_only did not round-trip: %+v", got)
	}
}
