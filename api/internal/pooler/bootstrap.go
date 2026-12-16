package pooler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Placeholder is what bootstrap-params.sh writes so the pooler stack can
// reference the parameters before the control plane has issued anything.
const Placeholder = "PLACEHOLDER"

// AuthUser is the pooler's own Postgres login: it can read pooler.auth and
// nothing else. The name is fixed by the pooler stack's PGB_AUTH_USER.
func AuthUser(platform string) string { return platform + "_pooler" }

// Params is the slice of the SSM client the bootstrap needs.
type Params interface {
	PutSecure(ctx context.Context, name, value string, tags map[string]string) error
	GetSecure(ctx context.Context, name string) (string, error)
}

// Names are the parameters under the pooler root (see infra/internal/outputs).
type Names struct{ CACert, CAKey, TLSCert, TLSKey, AuthPassword string }

func NamesUnder(root string) Names {
	root = strings.TrimRight(root, "/")
	return Names{CACert: root + "/ca-cert", CAKey: root + "/ca-key", TLSCert: root + "/tls-cert", TLSKey: root + "/tls-key", AuthPassword: root + "/auth-password"}
}

// Material is what the rest of the control plane needs after bootstrap.
type Material struct {
	CACertPEM    string
	AuthPassword string
}

// EnsureMaterial issues whatever is still a placeholder: the CA once, a
// server certificate for host whenever the stored one is missing, expired
// within a year or signed by a different CA, and the pooler's login password
// once. Existing values are never rotated here; rotation is a deliberate act.
func EnsureMaterial(ctx context.Context, p Params, n Names, platform, host string, tags map[string]string, log *slog.Logger) (Material, error) {
	get := func(name string) (string, error) {
		v, err := p.GetSecure(ctx, name)
		if err != nil {
			if errors.Is(err, errNotFound) || strings.Contains(strings.ToLower(err.Error()), "not found") {
				return "", nil
			}
			return "", err
		}
		if v == Placeholder {
			return "", nil
		}
		return v, nil
	}
	caCert, err := get(n.CACert)
	if err != nil {
		return Material{}, err
	}
	caKey, err := get(n.CAKey)
	if err != nil {
		return Material{}, err
	}
	var ca CA
	if caCert == "" || caKey == "" {
		ca, err = NewCA(platform)
		if err != nil {
			return Material{}, fmt.Errorf("pooler ca: %w", err)
		}
		if err := p.PutSecure(ctx, n.CAKey, ca.KeyPEM, tags); err != nil {
			return Material{}, err
		}
		if err := p.PutSecure(ctx, n.CACert, ca.CertPEM, tags); err != nil {
			return Material{}, err
		}
		log.Info("pooler: private CA created")
	} else {
		ca = CA{CertPEM: caCert, KeyPEM: caKey}
	}

	tlsCert, err := get(n.TLSCert)
	if err != nil {
		return Material{}, err
	}
	if tlsCert == "" || !ca.Valid(tlsCert, host) {
		leaf, err := ca.Issue(host)
		if err != nil {
			return Material{}, fmt.Errorf("pooler certificate: %w", err)
		}
		if err := p.PutSecure(ctx, n.TLSKey, leaf.KeyPEM, tags); err != nil {
			return Material{}, err
		}
		if err := p.PutSecure(ctx, n.TLSCert, leaf.CertPEM, tags); err != nil {
			return Material{}, err
		}
		log.Info("pooler: certificate issued", "host", host)
	}

	password, err := get(n.AuthPassword)
	if err != nil {
		return Material{}, err
	}
	if password == "" {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return Material{}, err
		}
		password = base64.RawURLEncoding.EncodeToString(b)
		if err := p.PutSecure(ctx, n.AuthPassword, password, tags); err != nil {
			return Material{}, err
		}
		log.Info("pooler: login created", "user", AuthUser(platform))
	}
	return Material{CACertPEM: ca.CertPEM, AuthPassword: password}, nil
}

// errNotFound lets a Params implementation signal a missing parameter with
// any error whose text says "not found"; awsx.ErrNotFound does.
var errNotFound = errors.New("not found")

// EnsureDatabase makes the pooler's login and the pooler.auth table it reads
// with auth_query, in the maintenance database the admin connection points
// at. Idempotent; re-run on every boot so a rotated password lands.
func EnsureDatabase(ctx context.Context, conn *pgx.Conn, platform, password string) error {
	user := pgx.Identifier{AuthUser(platform)}.Sanitize()
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, AuthUser(platform)).Scan(&exists); err != nil {
		return err
	}
	stmt := `CREATE ROLE %s WITH LOGIN PASSWORD %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT CONNECTION LIMIT 20`
	if exists {
		stmt = `ALTER ROLE %s WITH LOGIN PASSWORD %s`
	}
	if _, err := conn.Exec(ctx, fmt.Sprintf(stmt, user, quote(password))); err != nil {
		return fmt.Errorf("pooler role: %w", err)
	}
	for _, q := range []string{
		`CREATE SCHEMA IF NOT EXISTS pooler`,
		`CREATE TABLE IF NOT EXISTS pooler.auth (usename TEXT PRIMARY KEY, passwd TEXT NOT NULL, updated_at TIMESTAMPTZ NOT NULL DEFAULT now())`,
		`REVOKE ALL ON SCHEMA pooler FROM PUBLIC`,
		`REVOKE ALL ON pooler.auth FROM PUBLIC`,
		`GRANT USAGE ON SCHEMA pooler TO ` + user,
		`GRANT SELECT ON pooler.auth TO ` + user,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			return fmt.Errorf("pooler auth table: %w", err)
		}
	}
	return nil
}

// SetAuth stores the SCRAM verifier PgBouncer will authenticate role with.
// The caller sets the same verifier as the role's password.
func SetAuth(ctx context.Context, conn *pgx.Conn, role, verifier string) error {
	_, err := conn.Exec(ctx, `INSERT INTO pooler.auth (usename, passwd, updated_at) VALUES ($1, $2, now()) ON CONFLICT (usename) DO UPDATE SET passwd = EXCLUDED.passwd, updated_at = now()`, role, verifier)
	return err
}

// DeleteAuth forgets a role, on app deletion.
func DeleteAuth(ctx context.Context, conn *pgx.Conn, role string) error {
	_, err := conn.Exec(ctx, `DELETE FROM pooler.auth WHERE usename = $1`, role)
	return err
}

// HasAuth reports whether the pooler can authenticate role.
func HasAuth(ctx context.Context, conn *pgx.Conn, role string) (bool, error) {
	var ok bool
	err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pooler.auth WHERE usename = $1)`, role).Scan(&ok)
	return ok, err
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
