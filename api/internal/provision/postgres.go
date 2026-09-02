// Package provision creates and destroys per-app databases on the shared
// Postgres instance. Each app gets its own DATABASE and its own ROLE that
// owns it and can connect to nothing else.
package provision

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Postgres provisions app databases using an admin connection string.
type Postgres struct {
	adminURL string // must point at a maintenance database, e.g. .../postgres
	host     string
	port     string
	sslmode  string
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
	return &Postgres{adminURL: adminURL, host: u.Hostname(), port: u.Port(), sslmode: ssl}, nil
}

// Names derived from the app name. Hyphens become underscores because they
// are the only character allowed in app names that Postgres identifiers
// dislike; the result is quoted anyway.
func dbName(app string) string   { return "app_" + strings.ReplaceAll(app, "-", "_") }
func roleName(app string) string { return "app_" + strings.ReplaceAll(app, "-", "_") }

// Create makes the role and database (idempotently) and returns a connection
// URL for the app. Re-running rotates the role's password and returns the
// new URL, which is how "reset the database password" works.
func (p *Postgres) Create(ctx context.Context, app string) (string, error) {
	conn, err := pgx.Connect(ctx, p.adminURL)
	if err != nil {
		return "", fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)

	role, db := roleName(app), dbName(app)
	password, err := randomPassword()
	if err != nil {
		return "", err
	}

	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		_, err = conn.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s WITH LOGIN PASSWORD %s`, pgx.Identifier{role}.Sanitize(), quoteLiteral(password)))
	} else {
		_, err = conn.Exec(ctx, fmt.Sprintf(`CREATE ROLE %s WITH LOGIN PASSWORD %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT CONNECTION LIMIT 20`, pgx.Identifier{role}.Sanitize(), quoteLiteral(password)))
	}
	if err != nil {
		return "", fmt.Errorf("role: %w", err)
	}

	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, db).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		// RDS: the admin must be a member of the owner role to create a
		// database owned by it.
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

	u := url.URL{
		Scheme:   "postgresql",
		User:     url.UserPassword(role, password),
		Host:     p.host + ":" + p.port,
		Path:     "/" + db,
		RawQuery: "sslmode=" + p.sslmode,
	}
	return u.String(), nil
}

// Drop removes the database and role. Active connections are terminated
// first; this is a sandbox, nobody gets to hold a delete hostage.
func (p *Postgres) Drop(ctx context.Context, app string) error {
	conn, err := pgx.Connect(ctx, p.adminURL)
	if err != nil {
		return fmt.Errorf("connect as admin: %w", err)
	}
	defer conn.Close(ctx)

	role, db := roleName(app), dbName(app)
	_, _ = conn.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, db)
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
