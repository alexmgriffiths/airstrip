package provision

import (
	"airstrip/api/internal/domain"

	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestLimitsIntegration provisions an app against a real Postgres and checks
// the limits landed on the role, then that EnsureLimits re-applies
// a changed policy. Skipped unless AIRSTRIP_TEST_ADMIN_URL points at a
// maintenance database (a throwaway docker postgres is enough):
//
//	docker run -d --rm --name airstrip-prov-pg -e POSTGRES_PASSWORD=test -p 55433:5432 postgres:16
//	AIRSTRIP_TEST_ADMIN_URL='postgres://postgres:test@localhost:55433/postgres?sslmode=disable' go test ./internal/provision/ -run Integration -v
func TestLimitsIntegration(t *testing.T) {
	adminURL := os.Getenv("AIRSTRIP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("AIRSTRIP_TEST_ADMIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	p, err := New(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	app := "limits-test"
	t.Cleanup(func() { _ = p.Drop(context.Background(), app) })

	creds, err := p.Create(ctx, app, domain.TierStandard)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	url := creds.URL
	if !strings.Contains(url, "/app_limits_test?") || creds.DirectURL != "" {
		t.Fatalf("unexpected credentials %+v", creds)
	}
	assertLimits(t, ctx, adminURL, "app_limits_test", DefaultLimits)

	// The app's own session sees the role defaults.
	appConn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect as app: %v", err)
	}
	defer appConn.Close(ctx)
	var st, par string
	if err := appConn.QueryRow(ctx, `SELECT current_setting('statement_timeout'), current_setting('max_parallel_workers_per_gather')`).Scan(&st, &par); err != nil {
		t.Fatal(err)
	}
	if st != "30s" || par != "0" {
		t.Fatalf("session settings: statement_timeout=%s parallel=%s", st, par)
	}
	// And a statement past the limit is cancelled by the server.
	if _, err := appConn.Exec(ctx, `SET statement_timeout = '200ms'; SELECT pg_sleep(2)`); err == nil || !strings.Contains(err.Error(), "canceling statement") {
		t.Fatalf("expected statement timeout, got %v", err)
	}

	// A policy change reaches an existing role through EnsureLimits, and the
	// connection cap and storage come from the app's tier rather than from
	// the platform's defaults: moving the app up a tier raises them.
	tight := DefaultLimits
	tight.StatementTimeout = "15s"
	p.WithLimits(tight)
	if err := p.EnsureLimits(ctx, app, domain.TierReliable); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	want := tight
	want.Connections, want.StorageGB = 20, 10
	assertLimits(t, ctx, adminURL, "app_limits_test", want)
	if got := LimitsFor(domain.TierStandard); got.Connections != 10 || got.StorageGB != 2 {
		t.Fatalf("standard tier limits: %+v", got)
	}

	// Unknown app: nothing to do, no error.
	if err := p.EnsureLimits(ctx, "never-provisioned", domain.TierStandard); err != nil {
		t.Fatalf("ensure missing: %v", err)
	}
}

func assertLimits(t *testing.T, ctx context.Context, adminURL, role string, want Limits) {
	t.Helper()
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var connLimit int
	if err := conn.QueryRow(ctx, `SELECT rolconnlimit FROM pg_roles WHERE rolname = $1`, role).Scan(&connLimit); err != nil {
		t.Fatal(err)
	}
	if connLimit != want.Connections {
		t.Fatalf("connection limit %d, want %d", connLimit, want.Connections)
	}
	var settings []string
	if err := conn.QueryRow(ctx, `SELECT s.setconfig FROM pg_db_role_setting s JOIN pg_roles r ON r.oid = s.setrole WHERE r.rolname = $1 AND s.setdatabase = 0`, role).Scan(&settings); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(settings, ",")
	for _, w := range []string{"statement_timeout=" + want.StatementTimeout, "idle_in_transaction_session_timeout=" + want.IdleInTransaction, "lock_timeout=" + want.LockTimeout, "work_mem=" + want.WorkMem, "temp_file_limit=" + want.TempFileLimit, "max_parallel_workers_per_gather=0"} {
		if !strings.Contains(got, w) {
			t.Fatalf("role settings %q missing %q", got, w)
		}
	}
}

// TestGuardIntegration covers the database guard's levers and its reading
// of the instance: Stats sees the app database, its backends and its
// longest statement; TerminateBackends ends a session; SetReadOnly makes
// new sessions refuse writes (and the console's READ WRITE transaction
// still works); SetConnectionLimit closes or narrows the door; EnsureLimits
// opens it again.
func TestGuardIntegration(t *testing.T) {
	adminURL := os.Getenv("AIRSTRIP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("AIRSTRIP_TEST_ADMIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	p, err := New(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	app := "guard-test"
	t.Cleanup(func() { _ = p.Drop(context.Background(), app) })
	creds, err := p.Create(ctx, app, domain.TierStandard)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	url := creds.URL
	if name, ok := AppSlug(DBName(app)); !ok || name != app {
		t.Fatalf("AppSlug(%s) = %q %v", DBName(app), name, ok)
	}
	if _, ok := AppSlug("postgres"); ok {
		t.Fatal("postgres is not an app database")
	}

	// A long statement from the app shows up as the longest one.
	sleeper, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer sleeper.Close(context.Background())
	sleepErr := make(chan error, 1)
	go func() {
		_, err := sleeper.Exec(ctx, `SELECT pg_sleep(20) -- guard-test`)
		sleepErr <- err
	}()
	time.Sleep(700 * time.Millisecond)

	st, err := p.Stats(ctx)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if st.MaxConnections <= 0 || st.Backends < 2 || st.TotalSizeBytes <= 0 || st.SampledAt.IsZero() {
		t.Fatalf("instance stats: %+v", st)
	}
	var d *DBStats
	for i := range st.Databases {
		if st.Databases[i].Name == "app_guard_test" {
			d = &st.Databases[i]
		}
	}
	if d == nil {
		t.Fatalf("app database missing from stats: %+v", st.Databases)
	}
	if d.App != app || d.Backends < 1 || d.SizeBytes <= 0 {
		t.Fatalf("db stats: %+v", *d)
	}
	if !strings.Contains(d.LongestQuery, "pg_sleep") || d.LongestQueryFor < 500*time.Millisecond {
		t.Fatalf("longest statement: %q for %s", d.LongestQuery, d.LongestQueryFor)
	}

	// TerminateBackends ends the sleeper's session.
	if err := p.TerminateBackends(ctx, app); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	select {
	case err := <-sleepErr:
		if err == nil {
			t.Fatal("the sleeping statement should have been terminated")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sleeping statement survived TerminateBackends")
	}

	// Read-only: new sessions default to read-only transactions; a write
	// fails; an explicit READ WRITE transaction (the console) still works.
	if err := p.SetReadOnly(ctx, app, true); err != nil {
		t.Fatalf("read only: %v", err)
	}
	ro, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	var setting string
	if err := ro.QueryRow(ctx, `SELECT current_setting('default_transaction_read_only')`).Scan(&setting); err != nil || setting != "on" {
		t.Fatalf("default_transaction_read_only = %q, %v", setting, err)
	}
	if _, err := ro.Exec(ctx, `CREATE TABLE t (id int)`); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected a read-only refusal, got %v", err)
	}
	tx, err := ro.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE t (id int)`); err != nil {
		t.Fatalf("READ WRITE transaction: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	ro.Close(ctx)
	if err := p.SetReadOnly(ctx, app, false); err != nil {
		t.Fatalf("writable: %v", err)
	}
	rw, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if err := rw.QueryRow(ctx, `SELECT current_setting('default_transaction_read_only')`).Scan(&setting); err != nil || setting != "off" {
		t.Fatalf("after reset: %q, %v", setting, err)
	}
	if _, err := rw.Exec(ctx, `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatalf("write after reset: %v", err)
	}
	rw.Close(ctx)

	// Connection limits: 0 closes the door, 1 admits one, EnsureLimits restores 10.
	if err := p.SetConnectionLimit(ctx, app, 0); err != nil {
		t.Fatalf("limit 0: %v", err)
	}
	if _, err := pgx.Connect(ctx, url); err == nil || !strings.Contains(err.Error(), "too many connections for role") {
		t.Fatalf("expected the connection to be refused, got %v", err)
	}
	if err := p.SetConnectionLimit(ctx, app, 1); err != nil {
		t.Fatalf("limit 1: %v", err)
	}
	one, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("the one allowed connection: %v", err)
	}
	if _, err := pgx.Connect(ctx, url); err == nil || !strings.Contains(err.Error(), "too many connections for role") {
		t.Fatalf("a second connection should be refused, got %v", err)
	}
	one.Close(ctx)
	if err := p.EnsureLimits(ctx, app, domain.TierStandard); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	assertLimits(t, ctx, adminURL, "app_guard_test", DefaultLimits)
}

// TestPoolerIntegration provisions with a pooler configured: the role's
// stored secret is the SCRAM verifier, the same verifier is in pooler.auth,
// DATABASE_URL points at the pooler while the direct URL still logs in, and
// deleting the app removes its auth row.
func TestPoolerIntegration(t *testing.T) {
	adminURL := os.Getenv("AIRSTRIP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("AIRSTRIP_TEST_ADMIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	p, err := New(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	p.WithPooler("pooler.test.local", 6432, "airstrip")
	app := "pooled-test"
	t.Cleanup(func() {
		_ = p.Drop(context.Background(), app)
		c, _ := pgx.Connect(context.Background(), adminURL)
		if c != nil {
			_, _ = c.Exec(context.Background(), `DROP TABLE IF EXISTS pooler.auth; DROP SCHEMA IF EXISTS pooler; DROP ROLE IF EXISTS airstrip_pooler`)
			c.Close(context.Background())
		}
	})
	if err := p.EnsurePooler(ctx, "pooler-pw"); err != nil {
		t.Fatalf("ensure pooler: %v", err)
	}
	if ok, err := p.HasPoolerAuth(ctx, app); err != nil || ok {
		t.Fatalf("not yet enrolled: %v %v", ok, err)
	}

	creds, err := p.Create(ctx, app, domain.TierStandard)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.Contains(creds.URL, "@pooler.test.local:6432/app_pooled_test?") || !strings.Contains(creds.DirectURL, "@localhost:") {
		t.Fatalf("urls: %+v", creds)
	}
	if ok, err := p.HasPoolerAuth(ctx, app); err != nil || !ok {
		t.Fatalf("enrolled: %v %v", ok, err)
	}

	// The plaintext in the direct URL logs in: Postgres accepted our verifier.
	conn, err := pgx.Connect(ctx, creds.DirectURL)
	if err != nil {
		t.Fatalf("direct login: %v", err)
	}
	conn.Close(ctx)

	// And what PgBouncer's auth_query returns is a SCRAM verifier, not a hash.
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	var stored string
	if err := admin.QueryRow(ctx, `SELECT passwd FROM pooler.auth WHERE usename = 'app_pooled_test'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "SCRAM-SHA-256$4096:") {
		t.Fatalf("auth row is not a verifier: %q", stored)
	}

	if err := p.Drop(ctx, app); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if ok, _ := p.HasPoolerAuth(ctx, app); ok {
		t.Fatal("auth row should be gone after drop")
	}
}

// The telemetry backend's metadata login and database: created once,
// re-keyed on a later boot, connectable with the string returned.
func TestTelemetryStoreIntegration(t *testing.T) {
	adminURL := os.Getenv("AIRSTRIP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("AIRSTRIP_TEST_ADMIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := New(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, _ := pgx.Connect(context.Background(), adminURL)
		if c != nil {
			_, _ = c.Exec(context.Background(), `DROP DATABASE IF EXISTS ttest_telemetry`)
			_, _ = c.Exec(context.Background(), `DROP ROLE IF EXISTS ttest_telemetry`)
			c.Close(context.Background())
		}
	})
	dsn, err := p.EnsureTelemetryStore(ctx, "ttest", "first-pw")
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !strings.Contains(dsn, "ttest_telemetry:first-pw@") || !strings.Contains(dsn, "/ttest_telemetry?") {
		t.Fatalf("dsn: %s", dsn)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect with the returned string: %v", err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE meta_probe (id int)`); err != nil {
		t.Fatalf("the login owns its database: %v", err)
	}
	conn.Close(ctx)
	// A later boot with a rotated password re-keys the role and keeps the database.
	dsn2, err := p.EnsureTelemetryStore(ctx, "ttest", "second-pw")
	if err != nil {
		t.Fatalf("re-ensure: %v", err)
	}
	conn, err = pgx.Connect(ctx, dsn2)
	if err != nil {
		t.Fatalf("connect after re-key: %v", err)
	}
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM meta_probe`).Scan(&n); err != nil {
		t.Fatalf("database kept: %v", err)
	}
	conn.Close(ctx)
	if _, err := pgx.Connect(ctx, dsn); err == nil {
		t.Fatal("the old password should no longer work")
	}
}
