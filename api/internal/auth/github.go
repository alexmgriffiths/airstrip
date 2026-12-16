package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
)

// UserStore is what sign-in and the middleware need from persistence.
type UserStore interface {
	UpsertGitHubUser(ctx context.Context, p store.GitHubProfile, operator bool) (domain.User, error)
	GetUser(ctx context.Context, id string) (domain.User, error)
	GetMembership(ctx context.Context, workspaceID, userID string) (domain.Membership, error)
	ListWorkspacesForUser(ctx context.Context, userID string) ([]domain.WorkspaceWithRole, error)
	CreateWorkspace(ctx context.Context, w *domain.Workspace, ownerID string) error
	SetCurrentWorkspace(ctx context.Context, userID, workspaceID string) error
	Audit(ctx context.Context, ev domain.AuditEvent) error
}

// GitHub is sign-in through the GitHub App's own OAuth client, plus the
// request middleware.
type GitHub struct {
	clientID       string
	clientSecret   string
	redirectURL    string
	operatorLogins map[string]bool // logins that become operators on sign-in
	sessions       *Sessions
	users          UserStore
	log            *slog.Logger
	client         *http.Client
	authorizeURL   string // overridable in tests
	tokenURL       string
	apiURL         string
}

// NewGitHub wires sign-in. publicURL is the externally visible origin
// (https://airstrip.example.com or http://localhost:8080).
func NewGitHub(clientID, clientSecret, publicURL string, operatorLogins []string, sessions *Sessions, users UserStore, log *slog.Logger) *GitHub {
	ops := map[string]bool{}
	for _, l := range operatorLogins {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" {
			ops[l] = true
		}
	}
	return &GitHub{
		clientID:       clientID,
		clientSecret:   clientSecret,
		redirectURL:    strings.TrimRight(publicURL, "/") + "/auth/callback",
		operatorLogins: ops,
		sessions:       sessions,
		users:          users,
		log:            log,
		client:         &http.Client{Timeout: 10 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)},
		authorizeURL:   "https://github.com/login/oauth/authorize",
		tokenURL:       "https://github.com/login/oauth/access_token",
		apiURL:         "https://api.github.com",
	}
}

// Configured reports whether the OAuth credentials are present.
func (g *GitHub) Configured() bool {
	return g.clientID != "" && g.clientSecret != ""
}

// HandleLogin starts the OAuth dance.
func (g *GitHub) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if !g.Configured() {
		http.Error(w, "Sign-in is not configured on this control plane yet; an operator needs to finish /setup/github", http.StatusServiceUnavailable)
		return
	}
	next := SafeNext(r.URL.Query().Get("next"))
	state := g.sessions.issueState(w, next)
	q := url.Values{}
	q.Set("client_id", g.clientID)
	q.Set("redirect_uri", g.redirectURL)
	q.Set("state", state)
	http.Redirect(w, r, g.authorizeURL+"?"+q.Encode(), http.StatusFound)
}

// HandleCallback exchanges the code, reads the profile and primary verified
// email, upserts the user, makes sure they have a workspace, and issues a
// session.
func (g *GitHub) HandleCallback(w http.ResponseWriter, r *http.Request) {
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
	token, err := g.exchange(ctx, q.Get("code"))
	if err != nil {
		g.log.Warn("oauth exchange failed", "err", err)
		http.Error(w, "sign-in failed", http.StatusUnauthorized)
		return
	}
	profile, err := g.profile(ctx, token)
	if err != nil {
		g.log.Warn("github profile", "err", err)
		http.Error(w, "sign-in failed: "+err.Error(), http.StatusUnauthorized)
		return
	}
	user, err := g.users.UpsertGitHubUser(ctx, profile, g.operatorLogins[strings.ToLower(profile.Login)])
	if err != nil {
		g.log.Error("upsert user", "err", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	wsID, err := g.ensureWorkspace(ctx, user)
	if err != nil {
		g.log.Error("ensure workspace", "err", err)
		http.Error(w, "sign-in failed", http.StatusInternalServerError)
		return
	}
	g.sessions.Issue(w, Session{UserID: user.ID, WorkspaceID: wsID})
	g.log.Info("signed in", "login", user.Login, "operator", user.Operator)
	http.Redirect(w, r, next, http.StatusFound)
}

// ensureWorkspace returns the workspace the session should start in: the
// user's current one when they still belong to it, otherwise their oldest
// membership, otherwise a personal workspace named after their login
// (created now: the first sign-in ever, or a user removed from everything).
func (g *GitHub) ensureWorkspace(ctx context.Context, user domain.User) (string, error) {
	if user.CurrentWorkspaceID != "" {
		if _, err := g.users.GetMembership(ctx, user.CurrentWorkspaceID, user.ID); err == nil {
			return user.CurrentWorkspaceID, nil
		}
	}
	list, err := g.users.ListWorkspacesForUser(ctx, user.ID)
	if err != nil {
		return "", err
	}
	if len(list) > 0 {
		if err := g.users.SetCurrentWorkspace(ctx, user.ID, list[0].ID); err != nil {
			return "", err
		}
		return list[0].ID, nil
	}
	name := user.Login
	if name == "" {
		name = user.Email
	}
	ws := domain.Workspace{Slug: domain.WorkspaceSlug(user.Login), Name: name}
	if err := g.users.CreateWorkspace(ctx, &ws, user.ID); err != nil {
		return "", err
	}
	_ = g.users.Audit(ctx, domain.AuditEvent{WorkspaceID: ws.ID, ActorID: user.ID, ActorEmail: user.Email, Action: "workspace.create", Detail: map[string]any{"name": ws.Name, "slug": ws.Slug, "personal": true}})
	return ws.ID, nil
}

// HandleLogout clears the session.
func (g *GitHub) HandleLogout(w http.ResponseWriter, _ *http.Request) {
	g.sessions.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

func (g *GitHub) exchange(ctx context.Context, code string) (string, error) {
	if code == "" {
		return "", errors.New("missing code")
	}
	form := url.Values{}
	form.Set("client_id", g.clientID)
	form.Set("client_secret", g.clientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", g.redirectURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Error != "" || out.AccessToken == "" {
		return "", fmt.Errorf("token exchange: %s %s", out.Error, out.Description)
	}
	return out.AccessToken, nil
}

type ghUser struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	Email     string `json:"email"`
}

type ghEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

// profile reads /user and /user/emails and picks the primary verified
// address. The App's "Email addresses" permission is what makes the second
// call answer.
func (g *GitHub) profile(ctx context.Context, token string) (store.GitHubProfile, error) {
	var u ghUser
	if err := g.get(ctx, token, "/user", &u); err != nil {
		return store.GitHubProfile{}, err
	}
	if u.ID == 0 || u.Login == "" {
		return store.GitHubProfile{}, errors.New("GitHub returned no user")
	}
	var emails []ghEmail
	if err := g.get(ctx, token, "/user/emails", &emails); err != nil {
		return store.GitHubProfile{}, fmt.Errorf("read email addresses (the GitHub App needs the \"Email addresses\" permission): %w", err)
	}
	email, ok := PrimaryVerifiedEmail(emails)
	if !ok {
		return store.GitHubProfile{}, errors.New("your GitHub account has no verified email address")
	}
	name := strings.TrimSpace(u.Name)
	if name == "" {
		name = u.Login
	}
	return store.GitHubProfile{ID: u.ID, Login: u.Login, Email: email, Name: name, AvatarURL: u.AvatarURL}, nil
}

// PrimaryVerifiedEmail picks the primary verified address, or any verified
// one when no primary is verified. Lowercased.
func PrimaryVerifiedEmail(emails []ghEmail) (string, bool) {
	var fallback string
	for _, e := range emails {
		if !e.Verified || e.Email == "" {
			continue
		}
		if e.Primary {
			return strings.ToLower(e.Email), true
		}
		if fallback == "" {
			fallback = strings.ToLower(e.Email)
		}
	}
	return fallback, fallback != ""
}

func (g *GitHub) get(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "deploy-control-plane")
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// --- middleware --------------------------------------------------------------

// RequireUser resolves the session to a user and the workspace they act in,
// and rejects with 401 otherwise. The workspace is the one in the cookie
// when the user still belongs to it, else the one on the user row, else
// their oldest membership; a user with no workspace at all still passes
// (WorkspaceID empty), so they can create or accept one.
func (g *GitHub) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, err := g.sessions.Read(r)
		if err != nil {
			unauthorized(w)
			return
		}
		user, err := g.users.GetUser(r.Context(), sess.UserID)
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
		user = g.resolveWorkspace(r.Context(), user, sess.WorkspaceID)
		telemetry.SetAttributes(r.Context(), attribute.String("user.id", user.ID), attribute.String("workspace.id", user.WorkspaceID))
		next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), user)))
	})
}

func (g *GitHub) resolveWorkspace(ctx context.Context, user domain.User, fromCookie string) domain.User {
	for _, cand := range []string{fromCookie, user.CurrentWorkspaceID} {
		if cand == "" {
			continue
		}
		if m, err := g.users.GetMembership(ctx, cand, user.ID); err == nil {
			user.WorkspaceID, user.Role = cand, m.Role
			if cand != user.CurrentWorkspaceID {
				_ = g.users.SetCurrentWorkspace(ctx, user.ID, cand)
			}
			return user
		}
	}
	if list, err := g.users.ListWorkspacesForUser(ctx, user.ID); err == nil && len(list) > 0 {
		user.WorkspaceID, user.Role = list[0].ID, list[0].Role
		_ = g.users.SetCurrentWorkspace(ctx, user.ID, list[0].ID)
	}
	return user
}

// RequireWorkspace must wrap a handler already behind RequireUser: the
// caller has to be acting in a workspace.
func RequireWorkspace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || u.WorkspaceID == "" {
			forbidden(w, "you are not in a workspace; create one or accept an invitation")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireWorkspaceAdmin must wrap a handler already behind RequireUser: the
// caller has to be an admin or owner of the workspace they act in.
func RequireWorkspaceAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || u.WorkspaceID == "" {
			forbidden(w, "you are not in a workspace; create one or accept an invitation")
			return
		}
		if !u.CanManageWorkspace() {
			forbidden(w, "workspace admins only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireOperator must wrap a handler already behind RequireUser.
func RequireOperator(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || !u.Operator {
			forbidden(w, "operators only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func forbidden(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	http.Error(w, `{"error":"`+msg+`"}`, http.StatusForbidden)
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	http.Error(w, `{"error":"sign in required"}`, http.StatusUnauthorized)
}
