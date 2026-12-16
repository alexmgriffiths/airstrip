package auth

import (
	"crypto/hmac"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// Signed, expiring state tokens for flows that leave the site and come
// back without a session, like a GitHub App installation that ends on the
// App's setup URL. The token carries a payload (a workspace id) and an
// expiry, signed the same way the session cookie is.

// SignState returns a token for payload that VerifyState accepts for ttl.
// The payload must not contain "|".
func (s *Sessions) SignState(payload string, ttl time.Duration) string {
	exp := time.Now().Add(ttl).Unix()
	body := payload + "|" + strconv.FormatInt(exp, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(body + "|" + s.sign(body)))
}

// VerifyState returns the payload of a token SignState produced, or ok
// false when the token is malformed, tampered with or expired.
func (s *Sessions) VerifyState(token string) (payload string, ok bool) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", false
	}
	payload, expStr, sig := parts[0], parts[1], parts[2]
	if !hmac.Equal([]byte(sig), []byte(s.sign(payload+"|"+expStr))) {
		return "", false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp || payload == "" {
		return "", false
	}
	return payload, true
}
