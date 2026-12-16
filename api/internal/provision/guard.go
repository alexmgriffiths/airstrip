package provision

// What the database guard (internal/dbguard) needs from the instance: a
// per-database reading of the activity counters, and the levers it pulls
// on one app's role when that app is hurting the instance.

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Stats is one reading of the instance's activity counters.
type Stats struct {
	SampledAt      time.Time
	MaxConnections int // max_connections
	Backends       int // client backends on the whole instance
	TotalBlksRead  int64
	TotalSizeBytes int64     // every database on the instance
	Databases      []DBStats // app databases only
}

// DBStats is one app database's counters. The counters are cumulative since
// the last stats reset; the guard works on the difference between readings.
type DBStats struct {
	Name         string // datname
	App          string // the slug of the app it belongs to
	Backends     int
	ActiveTimeMS float64 // pg_stat_database.active_time (PG14+), ms spent running statements
	BlksRead     int64
	TempBytes    int64
	SizeBytes    int64
	// The statement that has been running the longest right now, if any.
	LongestQuery    string // truncated to 200 characters
	LongestQueryFor time.Duration
}

// Stats reads the activity counters for every app database. One connection,
// three queries.
func (p *Postgres) Stats(ctx context.Context) (Stats, error) {
	conn, err := p.connect(ctx)
	if err != nil {
		return Stats{}, fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)

	st := Stats{SampledAt: time.Now()}
	if err := conn.QueryRow(ctx, `
		SELECT (SELECT setting::int FROM pg_settings WHERE name = 'max_connections'),
		       (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend'),
		       (SELECT coalesce(sum(blks_read), 0) FROM pg_stat_database WHERE datname IS NOT NULL),
		       (SELECT coalesce(sum(pg_database_size(datname)), 0) FROM pg_database WHERE NOT datistemplate)`).
		Scan(&st.MaxConnections, &st.Backends, &st.TotalBlksRead, &st.TotalSizeBytes); err != nil {
		return Stats{}, fmt.Errorf("instance stats: %w", err)
	}

	rows, err := conn.Query(ctx, `
		SELECT d.datname, d.numbackends, coalesce(d.active_time, 0), d.blks_read, d.temp_bytes, pg_database_size(d.datname)
		FROM pg_stat_database d
		WHERE d.datname LIKE 'app\_%'
		ORDER BY d.datname`)
	if err != nil {
		return Stats{}, fmt.Errorf("database stats: %w", err)
	}
	byName := map[string]int{}
	for rows.Next() {
		var d DBStats
		if err := rows.Scan(&d.Name, &d.Backends, &d.ActiveTimeMS, &d.BlksRead, &d.TempBytes, &d.SizeBytes); err != nil {
			rows.Close()
			return Stats{}, err
		}
		d.App, _ = AppSlug(d.Name)
		byName[d.Name] = len(st.Databases)
		st.Databases = append(st.Databases, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}

	// The longest-running active statement per app database.
	rows, err = conn.Query(ctx, `
		SELECT datname, left(query, 200), extract(epoch FROM (now() - query_start)) * 1000
		FROM (
			SELECT datname, query, query_start,
			       row_number() OVER (PARTITION BY datname ORDER BY query_start) AS rn
			FROM pg_stat_activity
			WHERE state = 'active' AND datname LIKE 'app\_%' AND pid <> pg_backend_pid() AND query_start IS NOT NULL
		) x WHERE rn = 1`)
	if err != nil {
		return Stats{}, fmt.Errorf("longest statements: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, query string
		var ms float64
		if err := rows.Scan(&name, &query, &ms); err != nil {
			return Stats{}, err
		}
		if i, ok := byName[name]; ok {
			st.Databases[i].LongestQuery = query
			st.Databases[i].LongestQueryFor = time.Duration(ms * float64(time.Millisecond))
		}
	}
	return st, rows.Err()
}

// SetConnectionLimit caps how many sessions the app's role may open. 0
// means none, which is how a suspension works; EnsureLimits restores the
// standard value.
func (p *Postgres) SetConnectionLimit(ctx context.Context, app string, n int) error {
	conn, err := p.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s CONNECTION LIMIT %d`, pgx.Identifier{roleName(app)}.Sanitize(), n))
	if err != nil {
		return fmt.Errorf("connection limit: %w", err)
	}
	return nil
}

// SetReadOnly makes every new session of the app's role read-only (or
// undoes it). Existing sessions keep their setting; terminate them.
func (p *Postgres) SetReadOnly(ctx context.Context, app string, on bool) error {
	conn, err := p.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)
	id := pgx.Identifier{roleName(app)}.Sanitize()
	q := fmt.Sprintf(`ALTER ROLE %s RESET default_transaction_read_only`, id)
	if on {
		q = fmt.Sprintf(`ALTER ROLE %s SET default_transaction_read_only = on`, id)
	}
	if _, err := conn.Exec(ctx, q); err != nil {
		return fmt.Errorf("read only: %w", err)
	}
	return nil
}

// TerminateBackends ends every session on the app's database except the
// caller's, so a new connection limit or session default takes effect now.
func (p *Postgres) TerminateBackends(ctx context.Context, app string) error {
	conn, err := p.connect(ctx)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, dbName(app))
	if err != nil {
		return fmt.Errorf("terminate: %w", err)
	}
	return nil
}
