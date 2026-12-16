// Package provision creates and destroys per-app databases on the shared
// Postgres instance. Each app gets its own DATABASE and its own ROLE that
// owns it and can connect to nothing else. Every role also carries per-app
// limits (see Limits) so one app's connection leak or runaway query cannot
// slow the others on the same instance.
package provision

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/pooler"
	"github.com/exaring/otelpgx"
)

// Credentials is what Create hands back: the URL the app uses (through the
// connection pooler when one is configured) and the direct URL for anything
// that needs a session of its own: migrations, the Database tab.
type Credentials struct {
	URL       string
	DirectURL string // "" when there is no pooler; then URL is direct
}

// Limits is what one app's role may use of the shared instance. The
// connection cap is enforced by Postgres at login. The rest are role-level
// session defaults: Postgres applies them to every session the role opens,
// and while a session may SET a different value for itself, a leaked pool or
// a forgotten transaction never does, which is the failure these guard
// against. Parallel workers are off so one query is one core, which makes
// the connection cap a CPU cap as well.
type Limits struct {
	Connections            int    // CONNECTION LIMIT on the role
	StatementTimeout       string // longest a single statement may run
	IdleInTransaction      string // longest a transaction may sit open doing nothing
	LockTimeout            string // longest a statement waits for a lock
	WorkMem                string // per-operation sort/hash memory before spilling to disk
	TempFileLimit          string // total temp disk one session may use
	ParallelWorkersPerNode int    // 0: no parallel query, so a backend is one core
	// StorageGB is how much data one database comes with. Postgres has no
	// per-database quota, so the control plane measures the size and turns
	// the role read-only at the cap (see the dbguard package).
	StorageGB int
}

// DefaultLimits is what an app database on the standard tier comes with.
// The session defaults are the same on every tier; the connection cap and
// the storage a database holds scale with it (see LimitsFor).
var DefaultLimits = Limits{
	Connections:            10,
	StatementTimeout:       "30s",
	IdleInTransaction:      "60s",
	LockTimeout:            "5s",
	WorkMem:                "8MB",
	TempFileLimit:          "512MB",
	ParallelWorkersPerNode: 0,
	StorageGB:              2,
}

// LimitsFor is what one app's database comes with on a tier: the shared
// session defaults, with the tier's connection cap and storage. Nothing
// here is stored on the app; it is derived at provision and reconcile
// time from the tier the app runs on, so a tier change is one redeploy.
func LimitsFor(tier domain.AppTier) Limits {
	t := domain.LimitsFor(tier)
	l := DefaultLimits
	l.Connections, l.StorageGB = t.DBConnections, t.DBStorageGB
	return l
}

// Postgres provisions app databases using an admin connection string.
type Postgres struct {
	adminURL string // must point at a maintenance database, e.g. .../postgres
	host     string
	port     string
	sslmode  string
	limits   Limits      // session defaults; the tier decides connections and storage
	pooler   *poolerAddr // nil: apps connect straight to the instance
	platform string
}

type poolerAddr struct {
	host string
	port int
}

func New(adminURL string) (*Postgres, error) {
	u, err := url.Parse(adminURL)
	if err != nil {
		return nil, fmt.Errorf("admin url: %w", err)
	}
	ssl := u.Query().Get("sslmode")
	if ssl == "" {
		ssl = "require"
	}
	return &Postgres{adminURL: adminURL, host: u.Hostname(), port: u.Port(), sslmode: ssl, limits: DefaultLimits}, nil
}

// WithPooler routes app connections through the pooler at host:port. From
// then on each app role's password is stored as a SCRAM verifier, and the
// same verifier goes to pooler.auth so PgBouncer can authenticate the app
// and pass its proof through without ever holding a plaintext password.
func (p *Postgres) WithPooler(host string, port int, platform string) *Postgres {
	p.pooler = &poolerAddr{host: host, port: port}
	p.platform = platform
	return p
}

// WithLimits replaces the session defaults applied to every app role. The
// connection cap and storage in l are the standard tier's; the other tiers
// scale from domain.TierLimits.
func (p *Postgres) WithLimits(l Limits) *Postgres {
	p.limits = l
	return p
}

// limitsFor is what an app on this tier gets: the platform's session
// defaults with the tier's connection cap and storage.
func (p *Postgres) limitsFor(tier domain.AppTier) Limits {
	l := p.limits
	t := domain.LimitsFor(tier)
	l.Connections, l.StorageGB = t.DBConnections, t.DBStorageGB
	return l
}

// Names derived from the app slug. Hyphens become underscores because they
// are the only character allowed in slugs that Postgres identifiers
// dislike; the result is quoted anyway.
func dbName(app string) string   { return "app_" + strings.ReplaceAll(app, "-", "_") }
func roleName(app string) string { return "app_" + strings.ReplaceAll(app, "-", "_") }

// DBName is the name of the app's database on the instance.
func DBName(app string) string { return dbName(app) }

// AppSlug maps a database name back to the slug of the app it belongs to.
// Slugs allow only [a-z0-9-], so every underscore came from a hyphen and
// the mapping is unambiguous. ok is false for a database that is not an app's.
func AppSlug(datname string) (string, bool) {
	if !strings.HasPrefix(datname, "app_") || len(datname) == len("app_") {
		return "", false
	}
	return strings.ReplaceAll(strings.TrimPrefix(datname, "app_"), "_", "-"), true
}

// connect opens one traced admin session.
func (p *Postgres) connect(ctx context.Context) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(p.adminURL)
	if err != nil {
		return nil, err
	}
	cfg.Tracer = otelpgx.NewTracer()
	return pgx.ConnectConfig(ctx, cfg)
}

// Create makes the role and database (idempotently) and returns a connection
// URL for the app. Re-running rotates the role's password and returns the
// new URL, which is how "reset the database password" works.
func (p *Postgres) Create(ctx context.Context, app string, tier domain.AppTier) (Credentials, error) {
	conn, err := p.connect(ctx)
	if err != nil {
		return Credentials{}, fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)

	role, db := roleName(app), dbName(app)
	password, err := randomPassword()
	if err != nil {
		return Credentials{}, err
	}
	// With a pooler the role's stored secret is a SCRAM verifier we produced,
	// so the same verifier can be handed to PgBouncer; without one Postgres
	// hashes the plaintext itself.
	secret, verifier := password, ""
	if p.pooler != nil {
		if verifier, err = pooler.ScramVerifier(password); err != nil {
			return Credentials{}, err
		}
		secret = verifier
	}

	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&exists); err != nil {
		return Credentials{}, err
	}
	if exists {
		_, err = conn.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s WITH LOGIN PASSWORD %s`, pgx.Identifier{role}.Sanitize(), quoteLiteral(secret)))
	} else {
		_, err = conn.Exec(ctx, fmt.Sprintf(`CREATE ROLE %s WITH LOGIN PASSWORD %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`, pgx.Identifier{role}.Sanitize(), quoteLiteral(secret)))
	}
	if err != nil {
		return Credentials{}, fmt.Errorf("role: %w", err)
	}
	if err := applyLimits(ctx, conn, role, p.limitsFor(tier)); err != nil {
		return Credentials{}, err
	}
	if verifier != "" {
		if err := pooler.SetAuth(ctx, conn, role, verifier); err != nil {
			return Credentials{}, fmt.Errorf("pooler auth: %w", err)
		}
	}

	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, db).Scan(&exists); err != nil {
		return Credentials{}, err
	}
	if !exists {
		// RDS: the admin must be a member of the owner role to create a
		// database owned by it.
		if _, err := conn.Exec(ctx, fmt.Sprintf(`GRANT %s TO CURRENT_USER`, pgx.Identifier{role}.Sanitize())); err != nil {
			return Credentials{}, fmt.Errorf("grant: %w", err)
		}
		if _, err := conn.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER %s`, pgx.Identifier{db}.Sanitize(), pgx.Identifier{role}.Sanitize())); err != nil {
			return Credentials{}, fmt.Errorf("create database: %w", err)
		}
		if _, err := conn.Exec(ctx, fmt.Sprintf(`REVOKE CONNECT ON DATABASE %s FROM PUBLIC`, pgx.Identifier{db}.Sanitize())); err != nil {
			return Credentials{}, fmt.Errorf("revoke public: %w", err)
		}
	}

	direct := p.connURL(role, password, p.host+":"+p.port, db)
	if p.pooler == nil {
		return Credentials{URL: direct}, nil
	}
	return Credentials{
		URL:       p.connURL(role, password, fmt.Sprintf("%s:%d", p.pooler.host, p.pooler.port), db),
		DirectURL: direct,
	}, nil
}

func (p *Postgres) connURL(role, password, hostport, db string) string {
	u := url.URL{
		Scheme:   "postgresql",
		User:     url.UserPassword(role, password),
		Host:     hostport,
		Path:     "/" + db,
		RawQuery: "sslmode=" + p.sslmode,
	}
	return u.String()
}

// EnsurePooler makes the pooler's own login and the pooler.auth table it
// reads, using the password the control plane issued into SSM. Idempotent.
func (p *Postgres) EnsurePooler(ctx context.Context, password string) error {
	conn, err := p.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)
	return pooler.EnsureDatabase(ctx, conn, p.platform, password)
}

// TelemetryRole and TelemetryDB name the self-hosted telemetry backend's
// metadata login and database; the app_ prefix keeps them clear of any
// app's, whatever it is called.
func TelemetryRole(platform string) string { return platform + "_telemetry" }
func TelemetryDB(platform string) string   { return platform + "_telemetry" }

// EnsureTelemetryStore makes (or re-keys) the telemetry backend's metadata
// login and database and returns a connection string for it. Idempotent;
// the password is the one the control plane keeps in SSM, so a re-run after
// a rotation lands the new one.
func (p *Postgres) EnsureTelemetryStore(ctx context.Context, platform, password string) (string, error) {
	conn, err := p.connect(ctx)
	if err != nil {
		return "", fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)
	role, db := TelemetryRole(platform), TelemetryDB(platform)
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		_, err = conn.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s WITH LOGIN PASSWORD %s`, pgx.Identifier{role}.Sanitize(), quoteLiteral(password)))
	} else {
		_, err = conn.Exec(ctx, fmt.Sprintf(`CREATE ROLE %s WITH LOGIN PASSWORD %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`, pgx.Identifier{role}.Sanitize(), quoteLiteral(password)))
	}
	if err != nil {
		return "", fmt.Errorf("role: %w", err)
	}
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, db).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		if _, err := conn.Exec(ctx, fmt.Sprintf(`GRANT %s TO CURRENT_USER`, pgx.Identifier{role}.Sanitize())); err != nil {
			return "", fmt.Errorf("grant: %w", err)
		}
		if _, err := conn.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER %s`, pgx.Identifier{db}.Sanitize(), pgx.Identifier{role}.Sanitize())); err != nil {
			return "", fmt.Errorf("create database: %w", err)
		}
		if _, err := conn.Exec(ctx, fmt.Sprintf(`REVOKE CONNECT ON DATABASE %s FROM PUBLIC`, pgx.Identifier{db}.Sanitize())); err != nil {
			return "", fmt.Errorf("revoke public: %w", err)
		}
	}
	return p.connURL(role, password, p.host+":"+p.port, db), nil
}

// HasPoolerAuth reports whether the pooler can authenticate app, i.e. the app
// was provisioned (or re-provisioned) since the pooler was configured.
func (p *Postgres) HasPoolerAuth(ctx context.Context, app string) (bool, error) {
	conn, err := p.connect(ctx)
	if err != nil {
		return false, fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)
	return pooler.HasAuth(ctx, conn, roleName(app))
}

// EnsureLimits re-applies the limits an app's tier comes with to an
// existing role, for apps provisioned before the tier or the limits
// changed. It does nothing for an app whose role does not exist.
func (p *Postgres) EnsureLimits(ctx context.Context, app string, tier domain.AppTier) error {
	conn, err := p.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)

	role := roleName(app)
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return applyLimits(ctx, conn, role, p.limitsFor(tier))
}

// applyLimits sets the role's connection cap and session defaults. Every
// statement is idempotent, so it runs on each provision and each reconcile.
func applyLimits(ctx context.Context, conn *pgx.Conn, role string, l Limits) error {
	id := pgx.Identifier{role}.Sanitize()
	stmts := []string{
		fmt.Sprintf(`ALTER ROLE %s CONNECTION LIMIT %d`, id, l.Connections),
		fmt.Sprintf(`ALTER ROLE %s SET statement_timeout = %s`, id, quoteLiteral(l.StatementTimeout)),
		fmt.Sprintf(`ALTER ROLE %s SET idle_in_transaction_session_timeout = %s`, id, quoteLiteral(l.IdleInTransaction)),
		fmt.Sprintf(`ALTER ROLE %s SET lock_timeout = %s`, id, quoteLiteral(l.LockTimeout)),
		fmt.Sprintf(`ALTER ROLE %s SET work_mem = %s`, id, quoteLiteral(l.WorkMem)),
		fmt.Sprintf(`ALTER ROLE %s SET temp_file_limit = %s`, id, quoteLiteral(l.TempFileLimit)),
		fmt.Sprintf(`ALTER ROLE %s SET max_parallel_workers_per_gather = %d`, id, l.ParallelWorkersPerNode),
	}
	for _, q := range stmts {
		if _, err := conn.Exec(ctx, q); err != nil {
			return fmt.Errorf("limits: %w", err)
		}
	}
	return nil
}

// Drop removes the database and role. Active connections are terminated
// first; this is a sandbox, nobody gets to hold a delete hostage.
func (p *Postgres) Drop(ctx context.Context, app string) error {
	conn, err := p.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)

	role, db := roleName(app), dbName(app)
	_, _ = conn.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, db)
	if p.pooler != nil {
		if err := pooler.DeleteAuth(ctx, conn, role); err != nil {
			return fmt.Errorf("pooler auth: %w", err)
		}
	}
	if _, err := conn.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s`, pgx.Identifier{db}.Sanitize())); err != nil {
		return fmt.Errorf("drop database: %w", err)
	}
	if _, err := conn.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, pgx.Identifier{role}.Sanitize())); err != nil {
		return fmt.Errorf("drop role: %w", err)
	}
	return nil
}

func randomPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// AdminURL assembles the admin connection string from the RDS secret fields.
func AdminURL(username, password, host, port string) string {
	u := url.URL{
		Scheme:   "postgresql",
		User:     url.UserPassword(username, password),
		Host:     host + ":" + port,
		Path:     "/postgres",
		RawQuery: "sslmode=require",
	}
	return u.String()
}
