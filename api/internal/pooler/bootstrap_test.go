package pooler

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type fakeParams struct{ m map[string]string }

func (f *fakeParams) PutSecure(_ context.Context, name, value string, _ map[string]string) error {
	f.m[name] = value
	return nil
}
func (f *fakeParams) GetSecure(_ context.Context, name string) (string, error) {
	v, ok := f.m[name]
	if !ok {
		return "", errors.New("parameter not found")
	}
	return v, nil
}

func TestEnsureMaterial(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	n := NamesUnder("/airstrip/sandbox/pooler/")
	p := &fakeParams{m: map[string]string{n.CACert: Placeholder, n.CAKey: Placeholder, n.TLSCert: Placeholder}} // auth-password missing entirely

	m1, err := EnsureMaterial(ctx, p, n, "airstrip", "pooler.airstrip-sandbox.local", nil, log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m1.CACertPEM, "BEGIN CERTIFICATE") || m1.AuthPassword == "" {
		t.Fatal("material incomplete")
	}
	for _, k := range []string{n.CACert, n.CAKey, n.TLSCert, n.TLSKey, n.AuthPassword} {
		if v := p.m[k]; v == "" || v == Placeholder {
			t.Fatalf("%s not issued", k)
		}
	}
	// A second boot changes nothing.
	before := map[string]string{}
	for k, v := range p.m {
		before[k] = v
	}
	m2, err := EnsureMaterial(ctx, p, n, "airstrip", "pooler.airstrip-sandbox.local", nil, log)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range before {
		if p.m[k] != v {
			t.Fatalf("%s rotated on a quiet boot", k)
		}
	}
	if m2.AuthPassword != m1.AuthPassword {
		t.Fatal("password rotated")
	}
	// A new hostname gets a new certificate from the same CA.
	if _, err := EnsureMaterial(ctx, p, n, "airstrip", "pooler.airstrip-prod.local", nil, log); err != nil {
		t.Fatal(err)
	}
	if p.m[n.TLSCert] == before[n.TLSCert] || p.m[n.CACert] != before[n.CACert] {
		t.Fatal("expected a reissued leaf under the same CA")
	}
	ca := CA{CertPEM: p.m[n.CACert], KeyPEM: p.m[n.CAKey]}
	if !ca.Valid(p.m[n.TLSCert], "pooler.airstrip-prod.local") {
		t.Fatal("reissued certificate does not verify")
	}
}

// TestBootstrapIntegration runs the database side against a real Postgres:
// the pooler login, the auth table it may read, an app role whose password is
// a verifier, and PgBouncer's auth_query as that login. Skipped unless
// AIRSTRIP_TEST_ADMIN_URL is set.
func TestBootstrapIntegration(t *testing.T) {
	adminURL := os.Getenv("AIRSTRIP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("AIRSTRIP_TEST_ADMIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	t.Cleanup(func() {
		c := context.Background()
		_, _ = admin.Exec(c, `DROP ROLE IF EXISTS app_probe`)
		_, _ = admin.Exec(c, `DROP TABLE IF EXISTS pooler.auth`)
		_, _ = admin.Exec(c, `DROP SCHEMA IF EXISTS pooler`)
		_, _ = admin.Exec(c, `DROP ROLE IF EXISTS airstrip_pooler`)
	})

	if err := EnsureDatabase(ctx, admin, "airstrip", "first"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDatabase(ctx, admin, "airstrip", "second"); err != nil { // idempotent, rotates the login
		t.Fatal(err)
	}
	verifier, _ := ScramVerifier("app-secret")
	_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS app_probe`)
	if _, err := admin.Exec(ctx, `CREATE ROLE app_probe LOGIN PASSWORD '`+verifier+`'`); err != nil {
		t.Fatal(err)
	}
	if err := SetAuth(ctx, admin, "app_probe", verifier); err != nil {
		t.Fatal(err)
	}
	ok, err := HasAuth(ctx, admin, "app_probe")
	if err != nil || !ok {
		t.Fatalf("has auth: %v %v", ok, err)
	}

	// PgBouncer's auth_query, run exactly as the pooler login would.
	cfg, _ := pgx.ParseConfig(adminURL)
	cfg.User, cfg.Password = "airstrip_pooler", "second"
	pooler, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("pooler login: %v", err)
	}
	defer pooler.Close(ctx)
	var usename, passwd string
	if err := pooler.QueryRow(ctx, `SELECT usename, passwd FROM pooler.auth WHERE usename = $1`, "app_probe").Scan(&usename, &passwd); err != nil {
		t.Fatalf("auth_query as the pooler: %v", err)
	}
	if passwd != verifier {
		t.Fatal("verifier mismatch")
	}
	// And that login can do nothing else.
	if _, err := pooler.Exec(ctx, `INSERT INTO pooler.auth VALUES ('x', 'y')`); err == nil {
		t.Fatal("pooler login must be read-only on the auth table")
	}
	if err := DeleteAuth(ctx, admin, "app_probe"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := HasAuth(ctx, admin, "app_probe"); ok {
		t.Fatal("row should be gone")
	}
}
