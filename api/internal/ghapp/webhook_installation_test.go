package ghapp

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const installationBody = `{
  "action": "created",
  "installation": {
    "id": 42,
    "account": {"login": "acme", "id": 9, "type": "Organization"},
    "created_at": "2026-09-01T10:00:00Z",
    "suspended_at": null
  },
  "repositories": [{"id": 1, "full_name": "acme/demo"}]
}`

const installationReposBody = `{
  "action": "added",
  "installation": {"id": 42, "account": {"login": "acme", "id": 9, "type": "Organization"}, "suspended_at": "2026-09-02T10:00:00Z"},
  "repositories_added": [{"id": 2, "full_name": "acme/new"}],
  "repositories_removed": []
}`

func deliver(t *testing.T, h *WebhookHandler, event, body string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-Hub-Signature-256", sign("s3cret", body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestWebhookInstallationEvents(t *testing.T) {
	var got []InstallationEvent
	pushed := false
	h := NewWebhookHandler("s3cret", slog.Default(), func(PushEvent) { pushed = true })
	h.OnInstallation = func(ev InstallationEvent) { got = append(got, ev) }

	if code := deliver(t, h, "installation", installationBody); code != http.StatusAccepted {
		t.Fatalf("installation: status = %d, want 202", code)
	}
	if code := deliver(t, h, "installation_repositories", installationReposBody); code != http.StatusAccepted {
		t.Fatalf("installation_repositories: status = %d, want 202", code)
	}
	if pushed {
		t.Fatal("installation events must not reach onPush")
	}
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2", len(got))
	}
	created := got[0]
	if created.Event != "installation" || created.Action != "created" || created.Installation.ID != 42 ||
		created.Installation.Account.Login != "acme" || created.Installation.Account.Type != "Organization" || created.Installation.Account.ID != 9 ||
		created.Installation.Suspended() || created.Installation.CreatedAt.IsZero() {
		t.Fatalf("created event not decoded: %+v", created)
	}
	repos := got[1]
	if repos.Event != "installation_repositories" || repos.Action != "added" || !repos.Installation.Suspended() ||
		len(repos.RepositoriesAdded) != 1 || repos.RepositoriesAdded[0].FullName != "acme/new" || len(repos.RepositoriesRemoved) != 0 {
		t.Fatalf("repositories event not decoded: %+v", repos)
	}

	// A push still goes to onPush; a malformed installation payload is a 400;
	// with no OnInstallation the event is acknowledged.
	if code := deliver(t, h, "push", pushBody); code != http.StatusAccepted || !pushed {
		t.Fatalf("push: status = %d pushed=%v", code, pushed)
	}
	if code := deliver(t, h, "installation", `{"action": "created"}`); code != http.StatusBadRequest {
		t.Fatalf("payload without an installation id: %d, want 400", code)
	}
	h.OnInstallation = nil
	if code := deliver(t, h, "installation", installationBody); code != http.StatusNoContent {
		t.Fatalf("no handler: status = %d, want 204", code)
	}
}
