package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"runway/api/internal/domain"
)

// UserStore is what the login flow needs from persistence.
type UserStore interface {
	UpsertUser(ctx context.Context, email, name string, bootstrapAdmin bool) (domain.User, error)
	GetUser(ctx context.Context, id string) (domain.User, error)
}

type Google struct {
	oauth       *oauth2.Config
	sessions    *Sessions
	users       UserStore
	domain      string   // allowed email domain, e.g. "fufild.com"
	adminEmails []string // always admins, regardless of sign-in order
	log         *slog.Logger
	client      *http.Client
}

// NewGoogle wires the OAuth client. publicURL is the externally visible
// origin (https://runway.sandbox.fufild.com or http://localhost:8080).
func NewGoogle(clientID, clientSecret, publicURL, allowedDomain string, adminEmails []string, sessions *Sessions, users UserStore, log *slog.Logger) *Google {
	return &Google{
		oauth: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			Endpoint:     google.Endpoint,
			RedirectURL:  strings.TrimRight(publicURL, "/") + "/auth/callback",
			Scopes:       []string{"openid", "email", "profile"},
		},
		sessions:    sessions,
		users:       users,
		domain:      strings.ToLower(allowedDomain),
		adminEmails: adminEmails,
		log:         log,
		client:      &http.Client{Timeout: 10 * time.Second},
	}
}

// Configured reports whether Google credentials are present.
func (g *Google) Configured() bool {
	return g.oauth.ClientID != "" && g.oauth.ClientSecret != ""
}

// HandleLogin starts the OAuth dance.
func (g *Google) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if !g.Configured() {
		http.Error(w, "Google sign-in is not configured on this control plane", http.StatusServiceUnavailable)
		return
	}
	next := SafeNext(r.URL.Query().Get("next"))
	state := g.sessions.issueState(w, next)
	url := g.oauth.AuthCodeURL(state,
		oauth2.SetAuthURLParam("hd", g.domain), // pre-selects the workspace domain in Google's picker
		oauth2.SetAuthURLParam("prompt", "select_account"),
	)
	http.Redirect(w, r, url, http.StatusFound)
}

// HandleCallback exchanges the code, verifies the account is on the allowed
// domain, upserts the user and issues a session.
func (g *Google) HandleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		http.Error(w, "sign-in cancelled: "+e, http.StatusUnauthorized)
		return
	}
	next, ok := g.sessions.consumeState(w, r, q.Get("state"))
	if !ok {
		http.Error(w, "sign-in state mismatch; please try again", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	tok, err := g.oauth.Exchange(ctx, q.Get("code"))
	if err != nil {
		g.log.Warn("oauth exchange failed", "err", err)
		http.Error(w, "sign-in failed", http.StatusUnauthorized)
		return
	}
	info, err := g.userinfo(ctx, tok)
	if err != nil {
		g.log.Warn("userinfo failed", "err", err)
		http.Error(w, "sign-in failed", http.StatusUnauthorized)
		return
	}
	if err := g.allowed(info); err != nil {
		g.log.Warn("sign-in rejected", "email", info.Email, "reason", err)
		http.Error(w, "Only "+g.domain+" accounts can use this platform.", http.StatusForbidden)
		return
	}
	user, err := g.users.UpsertUser(ctx, strings.ToLower(info.Email), info.Name, g.isBootstrapAdmin(info.Email))
	if err != nil {
		g.log.Error("upsert user", "err", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	g.sessions.Issue(w, user.ID)
	g.log.Info("signed in", "email", user.Email, "role", user.Role)
	http.Redirect(w, r, next, http.StatusFound)
}

// HandleLogout clears the session.
func (g *Google) HandleLogout(w http.ResponseWriter, _ *http.Request) {
	g.sessions.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

type userInfo struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	HostedDomain  string `json:"hd"`
}

func (g *Google) userinfo(ctx context.Context, tok *oauth2.Token) (userInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return userInfo{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err := g.client.Do(req)
	if err != nil {
		return userInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return userInfo{}, fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	var info userInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return userInfo{}, err
	}
	return info, nil
}

// allowed enforces the domain restriction. Both the hosted-domain claim and
// the email suffix must match: `hd` proves it is a Workspace account on that
// domain rather than a consumer Gmail with a lookalike address.
func (g *Google) allowed(info userInfo) error {
	if !info.EmailVerified {
		return errors.New("email not verified")
	}
	email := strings.ToLower(info.Email)
	if !strings.HasSuffix(email, "@"+g.domain) {
		return errors.New("email domain mismatch")
	}
	if strings.ToLower(info.HostedDomain) != g.domain {
		return errors.New("hosted domain mismatch")
	}
	return nil
}

func (g *Google) isBootstrapAdmin(email string) bool {
	for _, a := range g.adminEmails {
		if strings.EqualFold(strings.TrimSpace(a), email) {
			return true
		}
	}
	return false
}

// --- middleware --------------------------------------------------------------

// RequireUser resolves the session to a user and rejects with 401 otherwise.
func (g *Google) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := g.sessions.UserID(r)
		if err != nil {
			unauthorized(w)
			return
		}
		user, err := g.users.GetUser(r.Context(), id)
		if err != nil {
			g.sessions.Clear(w)
			unauthorized(w)
			return
		}
		// Cross-site request forgery: the cookie is SameSite=Lax, and on top
		// of that any state-changing call must come from our own origin.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				http.Error(w, `{"error":"cross-site request rejected"}`, http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(withUser(r.Context(), user)))
	})
}

// RequireAdmin must wrap a handler already behind RequireUser.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || !u.IsAdmin() {
			w.Header().Set("Content-Type", "application/json")
			http.Error(w, `{"error":"admin only"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	http.Error(w, `{"error":"sign in required"}`, http.StatusUnauthorized)
}
