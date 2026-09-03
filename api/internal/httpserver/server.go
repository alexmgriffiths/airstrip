// Package httpserver wires HTTP routes to the control plane. It is deliberately
// stdlib-only: net/http's pattern router is enough and keeps the dependency
// surface tiny for something that holds AWS credentials.
package httpserver

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"runway/api/internal/auth"
	"runway/api/internal/config"
	"runway/api/internal/deploy"
	"runway/api/internal/egress"
	"runway/api/internal/ghapp"
	"runway/api/internal/store"
)

type Server struct {
	cfg     config.Config
	log     *slog.Logger
	mux     *http.ServeMux
	store   *store.Store
	deploy  *deploy.Service
	egress  *egress.Service
	gh      *ghapp.Client
	google  *auth.Google
	webhook *ghapp.WebhookHandler
	setup   *setupHandler
	ready   func() error
}

type Deps struct {
	Store  *store.Store
	Deploy *deploy.Service
	Egress *egress.Service
	GitHub *ghapp.Client
	Google *auth.Google
	Ready  func() error
	// SetupSSM lets the GitHub App setup flow write credentials to SSM. nil
	// means "show them on screen instead".
	SetupSSM setupSSM
}

func New(cfg config.Config, log *slog.Logger, d Deps) *Server {
	s := &Server{
		cfg:    cfg,
		log:    log,
		mux:    http.NewServeMux(),
		store:  d.Store,
		deploy: d.Deploy,
		egress: d.Egress,
		gh:     d.GitHub,
		google: d.Google,
		ready:  d.Ready,
	}
	if s.ready == nil {
		s.ready = func() error { return nil }
	}
	s.webhook = ghapp.NewWebhookHandler(cfg.GitHubWebhookSecret, log, s.onPush)
	s.setup = &setupHandler{cfg: cfg, gh: d.GitHub, ssm: d.SetupSSM, log: log}
	s.routes()
	return s
}

func (s *Server) routes() {
	m := s.mux

	// Liveness / readiness. ALB health checks hit /healthz.
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if err := s.ready(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})

	// GitHub App webhook. Signature-verified inside the handler.
	m.Handle("POST /webhooks/github", s.webhook)

	// Auth.
	m.HandleFunc("GET /auth/login", s.google.HandleLogin)
	m.HandleFunc("GET /auth/callback", s.google.HandleCallback)
	m.HandleFunc("POST /auth/logout", s.google.HandleLogout)

	// Public meta.
	m.HandleFunc("GET /api/v1/meta", s.handleMeta)

	// Signed-in API.
	user := s.google.RequireUser
	admin := func(h http.HandlerFunc) http.Handler { return user(auth.RequireAdmin(h)) }

	m.Handle("GET /api/v1/me", user(http.HandlerFunc(s.handleMe)))
	m.Handle("GET /api/v1/repos", user(http.HandlerFunc(s.handleRepos)))
	m.Handle("GET /api/v1/repos/{repoId}/plan", user(http.HandlerFunc(s.handlePlan)))
	m.Handle("POST /api/v1/repos/{repoId}/request", user(http.HandlerFunc(s.handleRepoRequest)))

	m.Handle("GET /api/v1/apps", user(http.HandlerFunc(s.handleListApps)))
	m.Handle("POST /api/v1/apps", user(http.HandlerFunc(s.handleCreateApp)))
	m.Handle("GET /api/v1/apps/{name}", user(s.withApp(s.handleGetApp)))
	m.Handle("PATCH /api/v1/apps/{name}", user(s.withApp(s.handleUpdateApp)))
	m.Handle("DELETE /api/v1/apps/{name}", user(s.withApp(s.handleDeleteApp)))
	m.Handle("POST /api/v1/apps/{name}/deploy", user(s.withApp(s.handleDeploy)))
	m.Handle("GET /api/v1/apps/{name}/deployments", user(s.withApp(s.handleListDeployments)))
	m.Handle("GET /api/v1/apps/{name}/deployments/{number}", user(s.withApp(s.handleGetDeployment)))
	m.Handle("POST /api/v1/apps/{name}/deployments/{number}/rollback", user(s.withApp(s.handleRollback)))
	m.Handle("GET /api/v1/apps/{name}/deployments/{number}/logs", user(s.withApp(s.handleBuildLogs)))
	m.Handle("POST /api/v1/apps/{name}/deployments/{number}/cancel", user(s.withApp(s.handleCancelDeployment)))
	m.Handle("GET /api/v1/apps/{name}/logs", user(s.withApp(s.handleRuntimeLogs)))
	m.Handle("GET /api/v1/apps/{name}/env", user(s.withApp(s.handleListEnv)))
	m.Handle("PUT /api/v1/apps/{name}/env", user(s.withApp(s.handleSetEnv)))
	m.Handle("DELETE /api/v1/apps/{name}/env/{key}", user(s.withApp(s.handleDeleteEnv)))
	m.Handle("POST /api/v1/apps/{name}/database", user(s.withApp(s.handleProvisionDatabase)))
	m.Handle("POST /api/v1/apps/{name}/storage", user(s.withApp(s.handleEnableStorage)))
	m.Handle("DELETE /api/v1/apps/{name}/storage", user(s.withApp(s.handleDisableStorage)))
	m.Handle("POST /api/v1/apps/{name}/cache", user(s.withApp(s.handleEnableCache)))
	m.Handle("DELETE /api/v1/apps/{name}/cache", user(s.withApp(s.handleDisableCache)))
	m.Handle("GET /api/v1/apps/{name}/audit", user(s.withApp(s.handleAppAudit)))
	m.Handle("GET /api/v1/apps/{name}/icon", user(s.withApp(s.handleIcon)))

	// Scheduled jobs: commands run inside the app's image on a schedule.
	m.Handle("GET /api/v1/apps/{name}/jobs", user(s.withApp(s.handleListJobs)))
	m.Handle("POST /api/v1/apps/{name}/jobs", user(s.withApp(s.handleCreateJob)))
	m.Handle("GET /api/v1/apps/{name}/jobs/runs", user(s.withApp(s.handleListJobRuns)))
	m.Handle("PATCH /api/v1/apps/{name}/jobs/{job}", user(s.withApp(s.handleUpdateJob)))
	m.Handle("DELETE /api/v1/apps/{name}/jobs/{job}", user(s.withApp(s.handleDeleteJob)))
	m.Handle("POST /api/v1/apps/{name}/jobs/{job}/run", user(s.withApp(s.handleRunJob)))

	// Database and Storage tabs, Redis flush. Each checks the add-on is attached.
	m.Handle("GET /api/v1/apps/{name}/db/tables", user(s.withApp(s.handleDBTables)))
	m.Handle("GET /api/v1/apps/{name}/db/tables/{table}/rows", user(s.withApp(s.handleDBRows)))
	m.Handle("POST /api/v1/apps/{name}/db/query", user(s.withApp(s.handleDBQuery)))
	m.Handle("GET /api/v1/apps/{name}/storage/objects", user(s.withApp(s.handleStorageList)))
	m.Handle("GET /api/v1/apps/{name}/storage/object", user(s.withApp(s.handleStorageHead)))
	m.Handle("POST /api/v1/apps/{name}/storage/presign", user(s.withApp(s.handleStoragePresign)))
	m.Handle("POST /api/v1/apps/{name}/storage/folders", user(s.withApp(s.handleStorageFolder)))
	m.Handle("POST /api/v1/apps/{name}/storage/delete", user(s.withApp(s.handleStorageDelete)))
	m.Handle("POST /api/v1/apps/{name}/cache/flush", user(s.withApp(s.handleCacheFlush)))
	m.Handle("GET /api/v1/apps/{name}/metrics", user(s.withApp(s.handleMetrics)))
	// Egress is moderation evidence: admins only, never the app's owner.
	m.Handle("GET /api/v1/apps/{name}/egress", user(auth.RequireAdmin(s.withApp(s.handleEgress))))
	m.Handle("PUT /api/v1/apps/{name}/notify", user(s.withApp(s.handleSetNotify)))

	m.Handle("GET /api/v1/admin/users", admin(s.handleAdminUsers))
	m.Handle("PATCH /api/v1/admin/users/{id}", admin(s.handleAdminSetRole))
	m.Handle("GET /api/v1/admin/audit", admin(s.handleAdminAudit))
	m.Handle("GET /api/v1/admin/allowlist", admin(s.handleAdminAllowlist))
	m.Handle("GET /api/v1/admin/allowlist/requests", admin(s.handleAdminAllowRequests))
	m.Handle("POST /api/v1/admin/allowlist/requests/dismiss", admin(s.handleAdminDismissRequest))
	m.Handle("GET /api/v1/admin/scan-allowlist", admin(s.handleAdminScanAllowlist))
	m.Handle("POST /api/v1/admin/scan-allowlist", admin(s.handleAdminAddScanAllow))
	m.Handle("DELETE /api/v1/admin/scan-allowlist/{id}", admin(s.handleAdminRemoveScanAllow))
	m.Handle("POST /api/v1/admin/allowlist", admin(s.handleAdminAddAllow))
	m.Handle("DELETE /api/v1/admin/allowlist/{pattern}", admin(s.handleAdminRemoveAllow))
	m.Handle("GET /api/v1/admin/notifications", admin(s.handleAdminNotifications))
	m.Handle("PUT /api/v1/admin/notifications/slack", admin(s.handleAdminSetSlack))
	m.Handle("POST /api/v1/admin/notifications/slack/test", admin(s.handleAdminTestSlack))

	// GitHub App one-click setup (admin).
	m.Handle("GET /setup/github", admin(s.setup.start))
	m.HandleFunc("GET /setup/github/callback", s.setup.callback)

	// Anything else is the UI.
	m.Handle("/", s.staticHandler())
}

// Handler returns the root handler with cross-cutting middleware applied.
func (s *Server) Handler() http.Handler {
	return s.logRequests(s.securityHeaders(s.mux))
}

// onPush is invoked for every verified push event.
func (s *Server) onPush(ev ghapp.PushEvent) {
	s.log.Info("push received", "repo", ev.Repository.FullName, "ref", ev.Ref, "sha", ev.After)
	go s.deploy.HandlePush(ev)
}

// --- static UI ---------------------------------------------------------------

func (s *Server) staticHandler() http.Handler {
	dir := s.cfg.StaticDir
	if dir == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "no such route")
				return
			}
			http.Error(w, "UI not bundled with this build; run `make web` for the dev server", http.StatusNotFound)
		})
	}
	index := filepath.Join(dir, "index.html")
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "no such route")
			return
		}
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fs.ServeHTTP(w, r)
			return
		}
		// SPA fallback.
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, index)
	})
}

// --- middleware --------------------------------------------------------------

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; form-action 'self' https://github.com; frame-ancestors 'none'")
		if !s.cfg.Local {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/auth/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			return
		}
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds()}
		if u, ok := auth.UserFrom(r.Context()); ok {
			attrs = append(attrs, "user", u.Email)
		}
		s.log.Info("http", attrs...)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// --- helpers -----------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail maps domain errors to statuses.
func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, deploy.ErrBusy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, deploy.ErrAWSUnavailable), errors.Is(err, deploy.ErrGitHubMissing), errors.Is(err, egress.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, ghapp.ErrNotInstalled):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, deploy.ErrNoImage):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, deploy.ErrAuthUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, deploy.ErrRepoNotAllowed), errors.Is(err, deploy.ErrPublicNeedsAdmin):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, deploy.ErrRepoAlreadyAllowed):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, deploy.ErrNotAttached), errors.Is(err, deploy.ErrNotInProgress):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "something went wrong; the details are in the control plane logs")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("invalid JSON body: " + err.Error())
	}
	return nil
}
