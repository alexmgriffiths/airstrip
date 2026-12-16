// Package dbview is the read/write window onto an app's Postgres database
// that the Database tab uses. Every connection is made with the app's own
// role (the DATABASE_URL the app itself receives), so the viewer can see
// exactly what the app can see and nothing else, whatever bugs the handler
// above it might have.
//
// Values come back as text (the simple query protocol always returns text),
// with the Postgres type name alongside so the UI can render booleans,
// numbers and nulls by shape. Rows are capped, statements time out, and the
// read-only mode is enforced by Postgres itself via a READ ONLY transaction.
package dbview

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	MaxRows          = 500
	StatementTimeout = 5 * time.Second
	connectTimeout   = 8 * time.Second
)

type Column struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
}

type Table struct {
	Schema    string   `json:"schema"`
	Name      string   `json:"name"`
	Rows      int64    `json:"rows"` // planner estimate, -1 when never analyzed
	SizeBytes int64    `json:"sizeBytes"`
	Columns   []Column `json:"columns"`
}

type ResultColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Result is a page of rows. A nil cell is SQL NULL.
type Result struct {
	Columns    []ResultColumn `json:"columns"`
	Rows       [][]*string    `json:"rows"`
	RowCount   int64          `json:"rowCount"`   // rows returned, or rows affected for a non-SELECT
	Truncated  bool           `json:"truncated"`  // more rows existed than MaxRows
	Command    string         `json:"command"`    // "SELECT", "UPDATE", ...
	DurationMs int64          `json:"durationMs"` // server round trip
}

var ErrBadIdentifier = errors.New("no such table or column")

func connect(ctx context.Context, url string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database url: %w", err)
	}
	cfg.ConnectTimeout = connectTimeout
	cfg.RuntimeParams["application_name"] = "platform-console"
	// Simple protocol: text results for every type, and $n parameters are
	// interpolated client-side, which is what lets LIMIT/OFFSET stay parameters.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	// Traced without the statement text: console SQL is the user's data.
	cfg.Tracer = otelpgx.NewTracer(otelpgx.WithDisableSQLStatementInAttributes())
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to the app database: %w", err)
	}
	return conn, nil
}

// Tables lists user tables with their columns, in schema and name order.
func Tables(ctx context.Context, url string) ([]Table, error) {
	conn, err := connect(ctx, url)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	return tables(ctx, conn)
}

const userTables = `c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%'`

func tables(ctx context.Context, conn *pgx.Conn) ([]Table, error) {
	rows, err := conn.Query(ctx, `
		SELECT n.nspname, c.relname, c.reltuples::bigint, pg_total_relation_size(c.oid)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE `+userTables+`
		ORDER BY n.nspname, c.relname`)
	if err != nil {
		return nil, err
	}
	var out []Table
	index := map[string]int{}
	for rows.Next() {
		var t Table
		if err := rows.Scan(&t.Schema, &t.Name, &t.Rows, &t.SizeBytes); err != nil {
			rows.Close()
			return nil, err
		}
		t.Columns = []Column{}
		index[t.Schema+"."+t.Name] = len(out)
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	cols, err := conn.Query(ctx, `
		SELECT n.nspname, c.relname, a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
		       EXISTS (SELECT 1 FROM pg_index i WHERE i.indrelid = c.oid AND i.indisprimary AND a.attnum = ANY(i.indkey))
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE a.attnum > 0 AND NOT a.attisdropped AND `+userTables+`
		ORDER BY n.nspname, c.relname, a.attnum`)
	if err != nil {
		return nil, err
	}
	defer cols.Close()
	for cols.Next() {
		var schema, table string
		var c Column
		if err := cols.Scan(&schema, &table, &c.Name, &c.Type, &c.Nullable, &c.PrimaryKey); err != nil {
			return nil, err
		}
		if i, ok := index[schema+"."+table]; ok {
			out[i].Columns = append(out[i].Columns, c)
		}
	}
	if out == nil {
		out = []Table{}
	}
	return out, cols.Err()
}

// Rows pages through one table. The table and sort column are validated
// against the catalog before any SQL is built, so nothing user-supplied is
// ever interpolated unchecked.
func Rows(ctx context.Context, url, schema, table string, limit, offset int, sortBy string, desc bool) (Result, Table, error) {
	conn, err := connect(ctx, url)
	if err != nil {
		return Result{}, Table{}, err
	}
	defer conn.Close(ctx)

	all, err := tables(ctx, conn)
	if err != nil {
		return Result{}, Table{}, err
	}
	var t *Table
	for i := range all {
		if all[i].Schema == schema && all[i].Name == table {
			t = &all[i]
			break
		}
	}
	if t == nil {
		return Result{}, Table{}, ErrBadIdentifier
	}
	if limit <= 0 || limit > MaxRows {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	order := ""
	if sortBy != "" {
		ok := false
		for _, c := range t.Columns {
			if c.Name == sortBy {
				ok = true
			}
		}
		if !ok {
			return Result{}, Table{}, ErrBadIdentifier
		}
		order = " ORDER BY " + pgx.Identifier{sortBy}.Sanitize()
		if desc {
			order += " DESC"
		}
		order += " NULLS LAST"
	} else {
		// Stable default: primary key if there is one.
		var pk []string
		for _, c := range t.Columns {
			if c.PrimaryKey {
				pk = append(pk, pgx.Identifier{c.Name}.Sanitize())
			}
		}
		if len(pk) > 0 {
			order = " ORDER BY " + strings.Join(pk, ", ")
		}
	}
	sql := "SELECT * FROM " + pgx.Identifier{schema, table}.Sanitize() + order + " LIMIT $1 OFFSET $2"
	res, err := run(ctx, conn, sql, limit+1, offset)
	if err != nil {
		return Result{}, Table{}, err
	}
	if len(res.Rows) > limit {
		res.Rows = res.Rows[:limit]
		res.Truncated = true
	}
	res.RowCount = int64(len(res.Rows))
	return res, *t, nil
}

// Query runs one statement. Without write, the transaction is READ ONLY and
// Postgres refuses any statement that would change data.
func Query(ctx context.Context, url, sql string, write bool) (Result, error) {
	sql = strings.TrimSpace(sql)
	if sql == "" {
		return Result{}, errors.New("nothing to run")
	}
	conn, err := connect(ctx, url)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close(ctx)

	mode := pgx.ReadOnly
	if write {
		mode = pgx.ReadWrite
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: mode})
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback(context.Background()) //nolint:errcheck // no-op after commit

	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = '%dms'", StatementTimeout.Milliseconds())); err != nil {
		return Result{}, err
	}
	res, err := run(ctx, tx, sql)
	if err != nil {
		return Result{}, friendly(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Result{}, friendly(err)
	}
	return res, nil
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func run(ctx context.Context, q querier, sql string, args ...any) (Result, error) {
	start := time.Now()
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()

	res := Result{Columns: []ResultColumn{}, Rows: [][]*string{}}
	for _, fd := range rows.FieldDescriptions() {
		res.Columns = append(res.Columns, ResultColumn{Name: fd.Name, Type: typeName(q, fd.DataTypeOID)})
	}
	for rows.Next() {
		if len(res.Rows) >= MaxRows+1 {
			res.Truncated = true
			break
		}
		raw := rows.RawValues()
		row := make([]*string, len(raw))
		for i, v := range raw {
			if v != nil {
				s := string(v)
				row[i] = &s
			}
		}
		res.Rows = append(res.Rows, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	if res.Truncated && len(res.Rows) > MaxRows {
		res.Rows = res.Rows[:MaxRows]
	}
	tag := rows.CommandTag()
	res.Command = commandOf(tag)
	if tag.Select() || len(res.Columns) > 0 {
		res.RowCount = int64(len(res.Rows))
	} else {
		res.RowCount = tag.RowsAffected()
	}
	res.DurationMs = time.Since(start).Milliseconds()
	return res, nil
}

func commandOf(tag pgconn.CommandTag) string {
	s := tag.String()
	if i := strings.IndexByte(s, ' '); i > 0 {
		return s[:i]
	}
	return s
}

func typeName(q querier, oid uint32) string {
	// Both *pgx.Conn and pgx.Tx lead to the connection's type map.
	var conn *pgx.Conn
	switch v := q.(type) {
	case *pgx.Conn:
		conn = v
	case pgx.Tx:
		conn = v.Conn()
	}
	if conn != nil {
		if t, ok := conn.TypeMap().TypeForOID(oid); ok {
			return t.Name
		}
	}
	return fmt.Sprintf("oid %d", oid)
}

// friendly turns the most common Postgres errors into one-line messages the
// UI can show as they are.
func friendly(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		msg := pgErr.Message
		if pgErr.Code == "25006" {
			msg = "This statement would change data. Switch to Read and write to run it."
		}
		if pgErr.Code == "57014" {
			msg = fmt.Sprintf("Cancelled: the statement ran longer than %s.", StatementTimeout)
		}
		if pgErr.Position > 0 {
			msg = fmt.Sprintf("%s (at character %d)", msg, pgErr.Position)
		}
		return errors.New(msg)
	}
	return err
}
