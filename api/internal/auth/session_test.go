package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionRoundTrip(t *testing.T) {
	s := NewSessions("0123456789abcdef0123456789abcdef", false)
	rec := httptest.NewRecorder()
	s.Issue(rec, Session{UserID: "user-1", WorkspaceID: "ws-1"})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	sess, err := s.Read(req)
	if err != nil || sess.UserID != "user-1" || sess.WorkspaceID != "ws-1" {
		t.Fatalf("got %+v, %v", sess, err)
	}

	// A session with no workspace yet round-trips too.
	rec2 := httptest.NewRecorder()
	s.Issue(rec2, Session{UserID: "user-2"})
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range rec2.Result().Cookies() {
		req2.AddCookie(c)
	}
	if sess, err := s.Read(req2); err != nil || sess.UserID != "user-2" || sess.WorkspaceID != "" {
		t.Fatalf("no-workspace session: %+v %v", sess, err)
	}

	// Tampered cookie must fail.
	other := NewSessions("another-secret-another-secret-xx", false)
	if _, err := other.Read(req); err == nil {
		t.Fatal("cookie signed with a different secret was accepted")
	}

	// No cookie must fail.
	if _, err := s.Read(httptest.NewRequest(http.MethodGet, "/", nil)); err == nil {
		t.Fatal("missing cookie accepted")
	}
}

func TestStateBindsNext(t *testing.T) {
	s := NewSessions("0123456789abcdef0123456789abcdef", false)
	rec := httptest.NewRecorder()
	state := s.issueState(rec, "/apps/x")

	req := httptest.NewRequest(http.MethodGet, "/auth/callback", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	next, ok := s.consumeState(httptest.NewRecorder(), req, state)
	if !ok || next != "/apps/x" {
		t.Fatalf("got %q %v", next, ok)
	}
	if _, ok := s.consumeState(httptest.NewRecorder(), req, "wrong"); ok {
		t.Fatal("wrong state accepted")
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"":                 "/",
		"/apps/a":          "/apps/a",
		"//evil.com":       "/",
		"https://evil.com": "/",
		"/ok?x=1":          "/ok?x=1",
		"/back\\evil":      "/",
		"javascript:alert": "/",
	}
	for in, want := range cases {
		if got := SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrimaryVerifiedEmail(t *testing.T) {
	got, ok := PrimaryVerifiedEmail([]ghEmail{
		{Email: "Old@Example.com", Verified: true},
		{Email: "Me@Example.com", Primary: true, Verified: true},
	})
	if !ok || got != "me@example.com" {
		t.Fatalf("primary: %q %v", got, ok)
	}
	got, ok = PrimaryVerifiedEmail([]ghEmail{
		{Email: "unverified@example.com", Primary: true},
		{Email: "second@example.com", Verified: true},
	})
	if !ok || got != "second@example.com" {
		t.Fatalf("fallback: %q %v", got, ok)
	}
	if _, ok := PrimaryVerifiedEmail([]ghEmail{{Email: "x@example.com", Primary: true}}); ok {
		t.Fatal("an unverified address must not be used")
	}
}
