// Package ghapp implements the GitHub App side of the platform: webhook
// receipt, app JWTs and installation tokens, repository reads, and the
// manifest flow that creates the App.
package ghapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

// maxWebhookBody caps what we will read from GitHub. Push payloads are small;
// anything larger is not a push we care about.
const maxWebhookBody = 1 << 20 // 1 MiB

// PushEvent is the subset of GitHub's push payload the control plane needs.
type PushEvent struct {
	Ref        string `json:"ref"`
	Before     string `json:"before"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		Owner         struct {
			Login string `json:"login"`
		} `json:"owner"`
	} `json:"repository"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	HeadCommit struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"head_commit"`
}

// IsDefaultBranch reports whether the push landed on the repo's default
// branch. The platform only deploys the default branch (no preview environments).
func (e PushEvent) IsDefaultBranch() bool {
	return e.Ref == "refs/heads/"+e.Repository.DefaultBranch
}

// PushFunc receives verified, non-delete pushes.
type PushFunc func(PushEvent)

// EventRepo is a repository as named in installation payloads.
type EventRepo struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}

// InstallationEvent is a verified "installation" or
// "installation_repositories" delivery: the App was installed, removed,
// suspended or unsuspended on an account, granted new permissions, or had
// repositories added to or removed from its reach.
type InstallationEvent struct {
	// Event is the X-GitHub-Event header: "installation" or "installation_repositories".
	Event string `json:"-"`
	// Action: created, deleted, suspend, unsuspend, new_permissions_accepted
	// for installation; added, removed for installation_repositories.
	Action              string       `json:"action"`
	Installation        Installation `json:"installation"`
	RepositoriesAdded   []EventRepo  `json:"repositories_added"`
	RepositoriesRemoved []EventRepo  `json:"repositories_removed"`
}

type WebhookHandler struct {
	secret []byte
	log    *slog.Logger
	onPush PushFunc
	// OnInstallation receives verified installation and
	// installation_repositories events. nil acknowledges them and does nothing.
	OnInstallation func(InstallationEvent)
}

func NewWebhookHandler(secret string, log *slog.Logger, onPush PushFunc) *WebhookHandler {
	return &WebhookHandler{secret: []byte(secret), log: log, onPush: onPush}
}

func (h *WebhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if len(body) > maxWebhookBody {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}

	if err := VerifySignature(h.secret, r.Header.Get("X-Hub-Signature-256"), body); err != nil {
		h.log.Warn("webhook signature rejected", "err", err, "delivery", r.Header.Get("X-GitHub-Delivery"))
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	event := r.Header.Get("X-GitHub-Event")
	switch event {
	case "ping":
		w.WriteHeader(http.StatusNoContent)
		return
	case "push":
		var ev PushEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			http.Error(w, "malformed push payload", http.StatusBadRequest)
			return
		}
		if ev.Deleted {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.onPush(ev)
		w.WriteHeader(http.StatusAccepted)
		return
	case "installation", "installation_repositories":
		var ev InstallationEvent
		if err := json.Unmarshal(body, &ev); err != nil || ev.Installation.ID == 0 {
			http.Error(w, "malformed installation payload", http.StatusBadRequest)
			return
		}
		ev.Event = event
		if h.OnInstallation == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.OnInstallation(ev)
		w.WriteHeader(http.StatusAccepted)
		return
	default:
		// repository, etc. Acknowledge so GitHub does not retry.
		h.log.Debug("ignoring webhook event", "event", event)
		w.WriteHeader(http.StatusNoContent)
	}
}

var (
	ErrNoSignature  = errors.New("missing X-Hub-Signature-256 header")
	ErrBadSignature = errors.New("signature mismatch")
)

// VerifySignature checks GitHub's sha256= HMAC header against the raw body.
func VerifySignature(secret []byte, header string, body []byte) error {
	if len(secret) == 0 {
		return errors.New("webhook secret not configured")
	}
	if header == "" {
		return ErrNoSignature
	}
	sig, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return ErrBadSignature
	}
	want, err := hex.DecodeString(sig)
	if err != nil {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	if !hmac.Equal(mac.Sum(nil), want) {
		return ErrBadSignature
	}
	return nil
}
