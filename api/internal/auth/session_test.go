package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionRoundTrip(t *testing.T) {
	s := NewSessions("0123456789abcdef0123456789abcdef", false)
	rec := httptest.NewRecorder()
	s.Issue(rec, "user-1")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	id, err := s.UserID(req)
	if err != nil || id != "user-1" {
		t.Fatalf("got %q, %v", id, err)
	}

	// Tampered cookie must fail.
	other := NewSessions("another-secret-another-secret-xx", false)
	if _, err := other.UserID(req); err == nil {
		t.Fatal("cookie signed with a different secret was accepted")
	}

	// No cookie must fail.
	if _, err := s.UserID(httptest.NewRequest(http.MethodGet, "/", nil)); err == nil {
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

func TestAllowedDomain(t *testing.T) {
	g := &Google{domain: "fufild.com"}
	ok := userInfo{Email: "a@fufild.com", EmailVerified: true, HostedDomain: "fufild.com"}
	if err := g.allowed(ok); err != nil {
		t.Fatal(err)
	}
	bad := []userInfo{
		{Email: "a@gmail.com", EmailVerified: true, HostedDomain: ""},
		{Email: "a@fufild.com", EmailVerified: false, HostedDomain: "fufild.com"},
		{Email: "a@fufild.com.evil.com", EmailVerified: true, HostedDomain: "fufild.com.evil.com"},
		{Email: "a@fufild.com", EmailVerified: true, HostedDomain: ""}, // consumer account with a matching alias
	}
	for _, b := range bad {
		if err := g.allowed(b); err == nil {
			t.Errorf("%+v should be rejected", b)
		}
	}
}
