// Package pooler holds what the control plane does for the connection
// pooler: the SCRAM verifiers that let PgBouncer authenticate an app without
// holding its password, and the private CA behind the pooler's TLS.
package pooler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	"golang.org/x/crypto/pbkdf2"
)

// scramIterations matches Postgres' default, so the verifier the control
// plane stores in pooler.auth is byte-for-byte the one the server would have
// generated, which is what lets PgBouncer pass the client's proof through.
const scramIterations = 4096

// ScramVerifier returns the Postgres SCRAM-SHA-256 secret for password:
//
//	SCRAM-SHA-256$<iterations>:<salt>$<StoredKey>:<ServerKey>
//
// Postgres accepts it verbatim in ALTER ROLE ... PASSWORD, and PgBouncer
// accepts it from auth_query. The same string goes to both.
func ScramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return scramVerifierWithSalt(password, salt), nil
}

func scramVerifierWithSalt(password string, salt []byte) string {
	salted := pbkdf2.Key([]byte(password), salt, scramIterations, sha256.Size, sha256.New)
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", scramIterations, b64(salt), b64(storedKey[:]), b64(serverKey))
}

func hmacSHA256(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}
