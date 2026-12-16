package pooler

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestScramVerifierShape(t *testing.T) {
	// Postgres: SCRAM-SHA-256$4096:<salt>$<StoredKey>:<ServerKey>, all base64.
	v, err := ScramVerifier("secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v, "SCRAM-SHA-256$4096:") {
		t.Fatalf("prefix: %s", v)
	}
	parts := strings.Split(strings.TrimPrefix(v, "SCRAM-SHA-256$4096:"), "$")
	if len(parts) != 2 {
		t.Fatalf("parts: %s", v)
	}
	keys := strings.Split(parts[1], ":")
	if len(keys) != 2 {
		t.Fatalf("keys: %s", v)
	}
	for _, b := range []string{parts[0], keys[0], keys[1]} {
		if raw, err := base64.StdEncoding.DecodeString(b); err != nil || len(raw) == 0 {
			t.Fatalf("not base64: %q", b)
		}
	}
	if raw, _ := base64.StdEncoding.DecodeString(keys[0]); len(raw) != 32 {
		t.Fatalf("stored key length %d", len(raw))
	}
}

func TestCAIssueAndValid(t *testing.T) {
	ca, err := NewCA("airstrip")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.Issue("pooler.airstrip-sandbox.local")
	if err != nil {
		t.Fatal(err)
	}
	if !ca.Valid(leaf.CertPEM, "pooler.airstrip-sandbox.local") {
		t.Fatal("issued certificate should verify against its CA")
	}
	if ca.Valid(leaf.CertPEM, "other.host") {
		t.Fatal("hostname must be checked")
	}
	other, _ := NewCA("airstrip")
	if other.Valid(leaf.CertPEM, "pooler.airstrip-sandbox.local") {
		t.Fatal("a different CA must not validate it")
	}
	if !strings.Contains(ca.CertPEM, "BEGIN CERTIFICATE") || !strings.Contains(leaf.KeyPEM, "EC PRIVATE KEY") {
		t.Fatal("PEM shape")
	}
}

// TestScramVerifierIntegration proves the verifier is exactly what Postgres
// expects: it becomes a role's password verbatim, and the plaintext then logs
// in. Skipped unless AIRSTRIP_TEST_ADMIN_URL points at a maintenance database.
func TestScramVerifierIntegration(t *testing.T) {
	adminURL := os.Getenv("AIRSTRIP_TEST_ADMIN_URL")
	if adminURL == "" {
		t.Skip("AIRSTRIP_TEST_ADMIN_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)

	verifier, err := ScramVerifier("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS scram_probe`)
	if _, err := admin.Exec(ctx, `CREATE ROLE scram_probe LOGIN PASSWORD '`+verifier+`'`); err != nil {
		t.Fatalf("postgres rejected the verifier: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP ROLE IF EXISTS scram_probe`) })

	cfg, err := pgx.ParseConfig(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.User, cfg.Password = "scram_probe", "correct horse battery staple"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("login with the plaintext failed, so the verifier is wrong: %v", err)
	}
	conn.Close(ctx)

	cfg.Password = "wrong"
	if c, err := pgx.ConnectConfig(ctx, cfg); err == nil {
		c.Close(ctx)
		t.Fatal("a wrong password must be refused")
	}
}
