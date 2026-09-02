package ghapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

const pushBody = `{
  "ref": "refs/heads/main",
  "before": "aaa",
  "after": "bbb",
  "repository": {"id": 1, "full_name": "fufild/demo", "default_branch": "main", "private": true, "owner": {"login": "fufild"}},
  "installation": {"id": 42},
  "head_commit": {"id": "bbb", "message": "ship it"}
}`

func TestVerifySignature(t *testing.T) {
	secret := []byte("s3cret")
	body := []byte("hello")

	if err := VerifySignature(secret, sign("s3cret", "hello"), body); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := VerifySignature(secret, sign("wrong", "hello"), body); err != ErrBadSignature {
		t.Fatalf("want ErrBadSignature, got %v", err)
	}
	if err := VerifySignature(secret, "", body); err != ErrNoSignature {
		t.Fatalf("want ErrNoSignature, got %v", err)
	}
	if err := VerifySignature(secret, "sha1=deadbeef", body); err != ErrBadSignature {
		t.Fatalf("want ErrBadSignature for wrong algo, got %v", err)
	}
	if err := VerifySignature(nil, sign("", "hello"), body); err == nil {
		t.Fatal("empty secret must be rejected")
	}
}

func TestWebhookPush(t *testing.T) {
	var got *PushEvent
	h := NewWebhookHandler("s3cret", slog.Default(), func(ev PushEvent) { got = &ev })

	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(pushBody))
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-Hub-Signature-256", sign("s3cret", pushBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
	if got == nil {
		t.Fatal("onPush not called")
	}
	if !got.IsDefaultBranch() {
		t.Fatalf("expected default-branch push, ref=%q default=%q", got.Ref, got.Repository.DefaultBranch)
	}
	if got.Installation.ID != 42 || got.After != "bbb" {
		t.Fatalf("payload not decoded: %+v", got)
	}
}

func TestWebhookRejectsBadSignature(t *testing.T) {
	called := false
	h := NewWebhookHandler("s3cret", slog.Default(), func(PushEvent) { called = true })

	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(pushBody))
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-Hub-Signature-256", sign("nope", pushBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if called {
		t.Fatal("onPush must not run for a bad signature")
	}
}

func TestWebhookIgnoresNonDefaultBranchDeletes(t *testing.T) {
	called := false
	h := NewWebhookHandler("s3cret", slog.Default(), func(PushEvent) { called = true })
	body := strings.Replace(pushBody, `"before": "aaa",`, `"before": "aaa", "deleted": true,`, 1)

	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-Hub-Signature-256", sign("s3cret", body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent || called {
		t.Fatalf("branch delete should be acknowledged and ignored: code=%d called=%v", rec.Code, called)
	}
}
