// Package auth implements sign-in with GitHub (the GitHub App's own OAuth
// credentials), the signed session cookie that follows, and the middleware
// that resolves a request to a user and the workspace they are acting in.
//
// Sessions are stateless: the cookie carries the user id, the current
// workspace id and an expiry, signed with HMAC-SHA256 under SESSION_SECRET.
// Revocation is by membership change or by rotating the secret.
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

	"airstrip/api/internal/domain"
)

const (
	SessionCookie = "platform_session"
	stateCookie   = "platform_oauth_state"
	sessionTTL    = 7 * 24 * time.Hour
)

type ctxKey struct{}

// UserFrom returns the signed-in user placed on the context by RequireUser,
// with WorkspaceID and Role set for the workspace the request acts in.
func UserFrom(ctx context.Context) (domain.User, bool) {
	u, ok := ctx.Value(ctxKey{}).(domain.User)
	return u, ok
}

// WithUser places a user on the context; the middleware does this, tests
// may too.
func WithUser(ctx context.Context, u domain.User) context.Context {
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

// Session is what a cookie carries.
type Session struct {
	UserID      string
	WorkspaceID string // the workspace the user is acting in; "" when none
}

// Issue writes a session cookie.
func (s *Sessions) Issue(w http.ResponseWriter, sess Session) {
	exp := time.Now().Add(sessionTTL).Unix()
	payload := sess.UserID + "|" + sess.WorkspaceID + "|" + strconv.FormatInt(exp, 10)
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

// Read extracts and verifies the session from the request's cookie.
func (s *Sessions) Read(r *http.Request) (Session, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return Session{}, errBadSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return Session{}, errBadSession
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 {
		return Session{}, errBadSession
	}
	userID, wsID, expStr, sig := parts[0], parts[1], parts[2], parts[3]
	if !hmac.Equal([]byte(sig), []byte(s.sign(userID+"|"+wsID+"|"+expStr))) {
		return Session{}, errBadSession
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp || userID == "" {
		return Session{}, errBadSession
	}
	return Session{UserID: userID, WorkspaceID: wsID}, nil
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
