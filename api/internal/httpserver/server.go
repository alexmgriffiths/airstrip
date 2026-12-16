// Package httpserver wires HTTP routes to the control plane. It is deliberately
// stdlib-only: net/http's pattern router is enough and keeps the dependency
// surface tiny for something that holds AWS credentials.
package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/billing"
	"airstrip/api/internal/config"
	"airstrip/api/internal/dbguard"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domains"
	"airstrip/api/internal/egress"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

type Server struct {
	cfg      config.Config
	log      *slog.Logger
	mux      *http.ServeMux
	store    *store.Store
	deploy   *deploy.Service
	egress   *egress.Service
	domains  *domains.Service // nil when custom domains are not wired
	guard    *dbguard.Guard   // nil when no database provisioner is configured
	billing  *billing.Service // never nil; reports configured: false without Stripe keys
	gh       githubApp
	github   *auth.GitHub
	sessions *auth.Sessions
	webhook  *ghapp.WebhookHandler
	setup    *setupHandler
	ready    func() error
}

// githubApp is the slice of the GitHub App client the API routes use:
// which App this is, what an installation looks like, and whether the
// person signed in administers the account one sits on. *ghapp.Client
// satisfies it; tests use a fake.
type githubApp interface {
	Configured() bool
	AppSlug(ctx context.Context) string
	AppURL(ctx context.Context) string
	ListReposFor(ctx context.Context, installationID int64) ([]ghapp.Repo, error)
	GetInstallation(ctx context.Context, installationID int64) (ghapp.Installation, error)
	AdministersAccount(ctx context.Context, in ghapp.Installation, login string) (bool, error)
	ConvertManifest(ctx context.Context, code string) (ghapp.Conversion, error)
}

type Deps struct {
	Store   *store.Store
	Deploy  *deploy.Service
	Egress  *egress.Service
	Domains *domains.Service
	Guard   *dbguard.Guard
	// Billing is the payment gate's service. nil builds one from the
	// configuration (not configured without Stripe keys: nothing is blocked).
	Billing  *billing.Service
	GitHub   githubApp
	SignIn   *auth.GitHub
	Sessions *auth.Sessions
	Ready    func() error
	// SetupSSM lets the GitHub App setup flow write credentials to SSM. nil
	// means "show them on screen instead".
	SetupSSM setupSSM
}

func New(cfg config.Config, log *slog.Logger, d Deps) *Server {
	s := &Server{
		cfg:      cfg,
		log:      log,
		mux:      http.NewServeMux(),
		store:    d.Store,
		deploy:   d.Deploy,
		egress:   d.Egress,
		domains:  d.Domains,
		guard:    d.Guard,
		billing:  d.Billing,
		gh:       d.GitHub,
		github:   d.SignIn,
		sessions: d.Sessions,
		ready:    d.Ready,
	}
	if s.ready == nil {
		s.ready = func() error { return nil }
	}
	if s.billing == nil {
		s.billing = billing.New(cfg, d.Store, log)
	}
	s.webhook = ghapp.NewWebhookHandler(cfg.GitHubWebhookSecret, log, s.onPush)
	s.webhook.OnInstallation = func(ev ghapp.InstallationEvent) { go s.onInstallation(ev) }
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
	m.HandleFunc("POST /webhooks/stripe", s.handleStripeWebhook)

	// Auth.
	m.HandleFunc("GET /auth/login", s.github.HandleLogin)
	m.HandleFunc("GET /auth/callback", s.github.HandleCallback)
	m.HandleFunc("POST /auth/logout", s.github.HandleLogout)

	// Public.
	m.HandleFunc("GET /api/v1/meta", s.handleMeta)
	// The repo settings file schema, served by the platform's name from STATIC_DIR.
	m.HandleFunc("GET /"+s.cfg.PlatformName+".schema.json", s.handleSchema)
	m.HandleFunc("GET /api/v1/invites/{token}", s.handleGetInvite)

	// Signed-in API. Three rings: any user, a member acting in a workspace,
	// and a workspace admin; operators are a fourth, platform-wide.
	user := s.github.RequireUser
	member := func(h http.Handler) http.Handler { return user(auth.RequireWorkspace(h)) }
	wsAdmin := func(h http.HandlerFunc) http.Handler { return user(auth.RequireWorkspaceAdmin(h)) }
	operator := func(h http.HandlerFunc) http.Handler { return user(auth.RequireOperator(h)) }

	m.Handle("GET /api/v1/me", user(http.HandlerFunc(s.handleMe)))
	// Closing the account: the user's own to do, like everything else here.
	m.Handle("DELETE /api/v1/me", user(http.HandlerFunc(s.handleCloseAccount)))
	m.Handle("PUT /api/v1/me/workspace", user(http.HandlerFunc(s.handleSwitchWorkspace)))
	m.Handle("GET /api/v1/workspaces", user(http.HandlerFunc(s.handleListWorkspaces)))
	m.Handle("POST /api/v1/workspaces", user(http.HandlerFunc(s.handleCreateWorkspace)))
	m.Handle("POST /api/v1/invites/{token}/accept", user(http.HandlerFunc(s.handleAcceptInvite)))

	// The current workspace: settings for admins, members list for everyone.
	m.Handle("PATCH /api/v1/workspace", wsAdmin(s.handlePatchWorkspace))
	// Deleting the workspace is the owner's, and only once its apps are gone.
	m.Handle("DELETE /api/v1/workspace", member(http.HandlerFunc(s.handleDeleteWorkspace)))
	m.Handle("GET /api/v1/workspace/members", member(http.HandlerFunc(s.handleListMembers)))
	m.Handle("PATCH /api/v1/workspace/members/{userId}", wsAdmin(s.handleSetMemberRole))
	m.Handle("DELETE /api/v1/workspace/members/{userId}", member(http.HandlerFunc(s.handleRemoveMember)))
	m.Handle("GET /api/v1/workspace/invites", wsAdmin(s.handleListInvites))
	m.Handle("POST /api/v1/workspace/invites", wsAdmin(s.handleCreateInvite))
	m.Handle("DELETE /api/v1/workspace/invites/{id}", wsAdmin(s.handleDeleteInvite))
	m.Handle("GET /api/v1/workspace/audit", wsAdmin(s.handleWorkspaceAudit))
	m.Handle("GET /api/v1/workspace/notifications", wsAdmin(s.handleNotifications))
	m.Handle("PUT /api/v1/workspace/notifications/slack", wsAdmin(s.handleSetSlack))
	m.Handle("POST /api/v1/workspace/notifications/slack/test", wsAdmin(s.handleTestSlack))
	// Billing: the card on file, the cap and the month so far.
	m.Handle("GET /api/v1/workspace/billing", member(http.HandlerFunc(s.handleBilling)))
	m.Handle("POST /api/v1/workspace/billing/setup-intent", wsAdmin(s.handleBillingSetupIntent))
	m.Handle("POST /api/v1/workspace/billing/payment-method", wsAdmin(s.handleBillingPaymentMethod))
	m.Handle("PUT /api/v1/workspace/billing/cap", wsAdmin(s.handleBillingCap))
	m.Handle("PUT /api/v1/workspace/billing/overages", wsAdmin(s.handleBillingOverages))
	m.Handle("POST /api/v1/workspace/billing/resume", wsAdmin(s.handleBillingResume))
	m.Handle("POST /api/v1/workspace/billing/cancel", wsAdmin(s.handleBillingCancel))
	// GitHub App installations attached to the workspace.
	m.Handle("GET /api/v1/workspace/github", wsAdmin(s.handleWorkspaceGitHub))
	m.Handle("POST /api/v1/workspace/github/{id}/claim", wsAdmin(s.handleClaimGitHub))
	m.Handle("DELETE /api/v1/workspace/github/{id}", wsAdmin(s.handleDetachGitHub))

	m.Handle("GET /api/v1/repos", member(http.HandlerFunc(s.handleRepos)))
	m.Handle("GET /api/v1/repos/{repoId}/plan", member(http.HandlerFunc(s.handlePlan)))

	m.Handle("GET /api/v1/apps", member(http.HandlerFunc(s.handleListApps)))
	m.Handle("POST /api/v1/apps", member(http.HandlerFunc(s.handleCreateApp)))
	m.Handle("GET /api/v1/apps/{name}", member(s.withApp(s.handleGetApp)))
	m.Handle("PATCH /api/v1/apps/{name}", member(s.withApp(s.handleUpdateApp)))
	m.Handle("DELETE /api/v1/apps/{name}", member(s.withApp(s.handleDeleteApp)))
	m.Handle("POST /api/v1/apps/{name}/runtime-notice/dismiss", member(s.withApp(s.handleDismissRuntimeNotice)))
	m.Handle("POST /api/v1/apps/{name}/deploy", member(s.withApp(s.handleDeploy)))
	m.Handle("GET /api/v1/apps/{name}/deployments", member(s.withApp(s.handleListDeployments)))
	m.Handle("GET /api/v1/apps/{name}/deployments/{number}", member(s.withApp(s.handleGetDeployment)))
	m.Handle("POST /api/v1/apps/{name}/deployments/{number}/rollback", member(s.withApp(s.handleRollback)))
	m.Handle("GET /api/v1/apps/{name}/deployments/{number}/logs", member(s.withApp(s.handleBuildLogs)))
	m.Handle("POST /api/v1/apps/{name}/deployments/{number}/override", member(s.withApp(s.handleOverrideScan)))
	m.Handle("POST /api/v1/apps/{name}/deployments/{number}/cancel", member(s.withApp(s.handleCancelDeployment)))
	m.Handle("GET /api/v1/apps/{name}/logs", member(s.withApp(s.handleRuntimeLogs)))
	m.Handle("GET /api/v1/apps/{name}/env", member(s.withApp(s.handleListEnv)))
	m.Handle("PUT /api/v1/apps/{name}/env", member(s.withApp(s.handleSetEnv)))
	m.Handle("DELETE /api/v1/apps/{name}/env/{key}", member(s.withApp(s.handleDeleteEnv)))
	m.Handle("POST /api/v1/apps/{name}/database", member(s.withApp(s.handleProvisionDatabase)))
	// Bringing a held database back: a workspace admin's, once a day per app.
	m.Handle("POST /api/v1/apps/{name}/database/resume", user(auth.RequireWorkspaceAdmin(s.withApp(s.handleResumeDatabase))))
	m.Handle("POST /api/v1/apps/{name}/storage", member(s.withApp(s.handleEnableStorage)))
	m.Handle("DELETE /api/v1/apps/{name}/storage", member(s.withApp(s.handleDisableStorage)))
	m.Handle("POST /api/v1/apps/{name}/cache", member(s.withApp(s.handleEnableCache)))
	m.Handle("DELETE /api/v1/apps/{name}/cache", member(s.withApp(s.handleDisableCache)))
	m.Handle("GET /api/v1/apps/{name}/audit", member(s.withApp(s.handleAppAudit)))
	m.Handle("GET /api/v1/apps/{name}/icon", member(s.withApp(s.handleIcon)))

	// Scheduled jobs: commands run inside the app's image on a schedule.
	m.Handle("GET /api/v1/apps/{name}/jobs", member(s.withApp(s.handleListJobs)))
	m.Handle("POST /api/v1/apps/{name}/jobs", member(s.withApp(s.handleCreateJob)))
	m.Handle("GET /api/v1/apps/{name}/jobs/runs", member(s.withApp(s.handleListJobRuns)))
	m.Handle("PATCH /api/v1/apps/{name}/jobs/{job}", member(s.withApp(s.handleUpdateJob)))
	m.Handle("DELETE /api/v1/apps/{name}/jobs/{job}", member(s.withApp(s.handleDeleteJob)))
	m.Handle("POST /api/v1/apps/{name}/jobs/{job}/run", member(s.withApp(s.handleRunJob)))

	// Database and Storage tabs, Redis flush. Each checks the add-on is attached.
	m.Handle("GET /api/v1/apps/{name}/db/tables", member(s.withApp(s.handleDBTables)))
	m.Handle("GET /api/v1/apps/{name}/db/tables/{table}/rows", member(s.withApp(s.handleDBRows)))
	m.Handle("POST /api/v1/apps/{name}/db/query", member(s.withApp(s.handleDBQuery)))
	m.Handle("GET /api/v1/apps/{name}/storage/objects", member(s.withApp(s.handleStorageList)))
	m.Handle("GET /api/v1/apps/{name}/storage/object", member(s.withApp(s.handleStorageHead)))
	m.Handle("POST /api/v1/apps/{name}/storage/presign", member(s.withApp(s.handleStoragePresign)))
	m.Handle("POST /api/v1/apps/{name}/storage/folders", member(s.withApp(s.handleStorageFolder)))
	m.Handle("POST /api/v1/apps/{name}/storage/delete", member(s.withApp(s.handleStorageDelete)))
	m.Handle("POST /api/v1/apps/{name}/cache/flush", member(s.withApp(s.handleCacheFlush)))
	m.Handle("GET /api/v1/apps/{name}/metrics", member(s.withApp(s.handleMetrics)))
	// Egress is moderation evidence: workspace admins only.
	m.Handle("GET /api/v1/apps/{name}/egress", user(auth.RequireWorkspaceAdmin(s.withApp(s.handleEgress))))
	m.Handle("PUT /api/v1/apps/{name}/notify", member(s.withApp(s.handleSetNotify)))
	// Custom domains: anyone in the workspace sees them; adding or removing
	// one is a workspace admin action (it changes what the app answers to).
	m.Handle("GET /api/v1/apps/{name}/domains", member(s.withApp(s.handleListDomains)))
	m.Handle("POST /api/v1/apps/{name}/domains", user(auth.RequireWorkspaceAdmin(s.withApp(s.handleAddDomain))))
	m.Handle("DELETE /api/v1/apps/{name}/domains/{domain}", user(auth.RequireWorkspaceAdmin(s.withApp(s.handleRemoveDomain))))

	// Operators: the platform-wide view.
	m.Handle("GET /api/v1/operator/users", operator(s.handleOperatorUsers))
	m.Handle("PATCH /api/v1/operator/users/{id}", operator(s.handleOperatorSetUser))
	m.Handle("GET /api/v1/operator/workspaces", operator(s.handleOperatorWorkspaces))
	m.Handle("PUT /api/v1/operator/workspaces/{id}/billing", operator(s.handleOperatorBilling))
	m.Handle("GET /api/v1/operator/audit", operator(s.handleOperatorAudit))
	m.Handle("GET /api/v1/operator/github/installations", operator(s.handleOperatorInstallations))
	m.Handle("PUT /api/v1/operator/github/installations/{id}", operator(s.handleOperatorAttachInstallation))
	// The shared database: what the guard sees, and the levers.
	m.Handle("GET /api/v1/operator/database", operator(s.handleOperatorDatabase))
	m.Handle("POST /api/v1/operator/database/{slug}/lift", operator(s.handleOperatorDatabaseAction("lift")))
	m.Handle("POST /api/v1/operator/database/{slug}/cooldown", operator(s.handleOperatorDatabaseAction("cooldown")))
	m.Handle("POST /api/v1/operator/database/{slug}/suspend", operator(s.handleOperatorDatabaseAction("suspend")))

	// GitHub App one-click setup: operators, or anyone until sign-in exists
	// (nobody can be an operator before then, and this is what creates it).
	m.Handle("GET /setup/github", s.setupGate(operator(s.setup.start)))
	m.HandleFunc("GET /setup/github/callback", s.setup.callback)
	// The App's setup URL: GitHub sends people here after installing it.
	m.HandleFunc("GET /setup/github/installed", s.handleGitHubInstalled)

	// Browser telemetry: the UI's OTLP/JSON traces, forwarded to the same
	// backend as the control plane's under the {platform}-web service name.
	m.Handle("POST /otel/v1/traces", user(http.HandlerFunc(s.handleBrowserTraces)))

	// Anything else is the UI.
	m.Handle("/", s.staticHandler())
}

// setupGate opens /setup/github before sign-in is configured and hands it
// to the operator-gated handler afterwards.
func (s *Server) setupGate(gated http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.github.Configured() {
			s.setup.start(w, r)
			return
		}
		gated.ServeHTTP(w, r)
	})
}

// Handler returns the root handler with cross-cutting middleware applied.
// The server span wraps everything but the health probes; inside it the
// route pattern names the span and the trace id goes out on X-Trace-Id.
func (s *Server) Handler() http.Handler {
	traced := otelhttp.NewHandler(s.traceContext(s.securityHeaders(s.mux)), "http.server",
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz" && r.URL.Path != "/readyz"
		}),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			if _, pattern := s.mux.Handler(r); pattern != "" && pattern != "/" {
				return pattern
			}
			return r.Method + " " + r.URL.Path
		}),
	)
	return s.logRequests(traced)
}

// traceContext names the server span after the mux pattern the request
// matched ("GET /api/v1/apps/{name}"), records it as http.route, and
// returns the trace id in X-Trace-Id so a support ticket can quote it.
func (s *Server) traceContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := s.mux.Handler(r); pattern != "" && pattern != "/" {
			telemetry.SetAttributes(r.Context(), semconv.HTTPRoute(pattern))
		}
		if id := telemetry.TraceID(r.Context()); id != "" {
			w.Header().Set("X-Trace-Id", id)
		}
		next.ServeHTTP(w, r)
	})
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
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' https://js.stripe.com; frame-src https://js.stripe.com https://hooks.stripe.com; connect-src 'self' https://api.stripe.com https://r.stripe.com https://m.stripe.network; img-src 'self' data:; style-src 'self' 'unsafe-inline'; form-action 'self' https://github.com; frame-ancestors 'none'")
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
			attrs = append(attrs, "user", u.Login, "workspace", u.WorkspaceID)
		}
		if id := rec.Header().Get("X-Trace-Id"); id != "" {
			attrs = append(attrs, "trace_id", id)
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
	var blocked *deploy.BillingBlocked
	switch {
	case errors.As(err, &blocked):
		// Payment required: the workspace needs a card or a higher cap.
		writeJSON(w, http.StatusPaymentRequired, map[string]string{"error": blocked.Message, "reason": blocked.Reason})
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, deploy.ErrBusy):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, deploy.ErrAWSUnavailable), errors.Is(err, deploy.ErrGitHubMissing), errors.Is(err, egress.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, deploy.ErrNoImage):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, deploy.ErrAuthUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, deploy.ErrNoInstallation), errors.Is(err, deploy.ErrPublicNeedsAdmin), errors.Is(err, deploy.ErrNoWorkspace), errors.Is(err, deploy.ErrOverrideNeedsAdmin):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, deploy.ErrNotAttached), errors.Is(err, deploy.ErrNotInProgress), errors.Is(err, deploy.ErrScanNotBlocked):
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

// handleSchema serves the JSON schema for the repo settings file
// ({platform}.json) from STATIC_DIR, whatever the bundled file is called:
// the file named after the platform first, else the only *.schema.json.
func (s *Server) handleSchema(w http.ResponseWriter, r *http.Request) {
	if s.cfg.StaticDir == "" {
		writeError(w, http.StatusNotFound, "no such route")
		return
	}
	p := filepath.Join(s.cfg.StaticDir, s.cfg.PlatformName+".schema.json")
	if _, err := os.Stat(p); err != nil {
		if m, _ := filepath.Glob(filepath.Join(s.cfg.StaticDir, "*.schema.json")); len(m) == 1 {
			p = m[0]
		}
	}
	w.Header().Set("Content-Type", "application/schema+json")
	http.ServeFile(w, r, p)
}
