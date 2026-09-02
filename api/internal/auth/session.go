// Package auth implements Google SSO (OAuth 2.0 / OpenID Connect) restricted
// to one email domain, and the signed session cookie that follows.
//
// Sessions are stateless: the cookie carries the user id and an expiry,
// signed with HMAC-SHA256 under SESSION_SECRET. Revocation is by role change
// or by rotating the secret.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"runway/api/internal/domain"
)

const (
	SessionCookie = "runway_session"
	stateCookie   = "runway_oauth_state"
	sessionTTL    = 7 * 24 * time.Hour
)

type ctxKey struct{}

// UserFrom returns the signed-in user placed on the context by RequireUser.
func UserFrom(ctx context.Context) (domain.User, bool) {
	u, ok := ctx.Value(ctxKey{}).(domain.User)
	return u, ok
}

func withUser(ctx context.Context, u domain.User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// Sessions signs and verifies cookies.
type Sessions struct {
	secret []byte
	secure bool // Secure attribute on cookies; off for plain-http local dev
}

func NewSessions(secret string, secure bool) *Sessions {
	return &Sessions{secret: []byte(secret), secure: secure}
}

// Issue writes a session cookie for the user.
func (s *Sessions) Issue(w http.ResponseWriter, userID string) {
	exp := time.Now().Add(sessionTTL).Unix()
	payload := userID + "|" + strconv.FormatInt(exp, 10)
	sig := s.sign(payload)
	value := base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + sig))
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(exp, 0),
	})
}

// Clear removes the session cookie.
func (s *Sessions) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

var errBadSession = errors.New("invalid session")

// UserID extracts and verifies the user id from the request's cookie.
func (s *Sessions) UserID(r *http.Request) (string, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return "", errBadSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return "", errBadSession
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", errBadSession
	}
	userID, expStr, sig := parts[0], parts[1], parts[2]
	if !hmac.Equal([]byte(sig), []byte(s.sign(userID+"|"+expStr))) {
		return "", errBadSession
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", errBadSession
	}
	return userID, nil
}

func (s *Sessions) sign(payload string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// --- OAuth state cookie ------------------------------------------------------

func (s *Sessions) issueState(w http.ResponseWriter, next string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := base64.RawURLEncoding.EncodeToString(b)
	// next is bound to state so a callback cannot redirect anywhere else.
	payload := state + "|" + next
	value := base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + s.sign(payload)))
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookie,
		Value:    value,
		Path:     "/auth",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
	return state
}

func (s *Sessions) consumeState(w http.ResponseWriter, r *http.Request, got string) (next string, ok bool) {
	defer http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/auth", MaxAge: -1, HttpOnly: true, Secure: s.secure})
	c, err := r.Cookie(stateCookie)
	if err != nil {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return "", false
	}
	parts := strings.SplitN(string(raw), "|", 3)
	if len(parts) != 3 {
		return "", false
	}
	state, next, sig := parts[0], parts[1], parts[2]
	if !hmac.Equal([]byte(sig), []byte(s.sign(state+"|"+next))) || !hmac.Equal([]byte(state), []byte(got)) {
		return "", false
	}
	return next, true
}

// SafeNext restricts post-login redirects to same-origin paths.
func SafeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, "\\") {
		return "/"
	}
	return next
}
