// Command api is the Runway control plane.
//
// It is the only component with AWS credentials. It receives GitHub App
// webhooks, runs builds in CodeBuild, materializes one CloudFormation stack per
// app, and serves the JSON API and the web UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"runway/api/internal/auth"
	"runway/api/internal/awsx"
	"runway/api/internal/config"
	"runway/api/internal/deploy"
	"runway/api/internal/egress"
	"runway/api/internal/ghapp"
	"runway/api/internal/httpserver"
	"runway/api/internal/store"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the local /healthz and exit (used by the container health check)")
	flag.Parse()
	if *healthcheck {
		os.Exit(probe())
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// AWS clients: always in the sandbox, opt-in locally.
	var clients *awsx.Clients
	if cfg.AWSConfigured() {
		clients, err = awsx.Load(ctx, cfg.AWSRegion)
		if err != nil {
			logger.Error("aws", "err", err)
			os.Exit(1)
		}
		// The Dex OIDC broker that fronts Google for gated apps. Its gRPC API
		// is on the private network; a dial failure only disables sign-in
		// gating, so it never blocks startup.
		if cfg.DexGRPCEndpoint != "" {
			if auth, err := awsx.NewDexAuth(cfg.DexGRPCEndpoint); err != nil {
				logger.Warn("dex broker unavailable; apps cannot require sign-in", "err", err)
			} else {
				clients.Auth = auth
			}
		}
	}

	dbURL, err := deploy.ControlPlaneDatabaseURL(ctx, cfg, clients)
	if err != nil {
		logger.Error("database", "err", err)
		os.Exit(1)
	}
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		logger.Error("database", "err", err)
		os.Exit(1)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		logger.Error("migrate", "err", err)
		os.Exit(1)
	}

	gh, err := ghapp.New(cfg.GitHubAppID, cfg.GitHubAppPrivateKey, cfg.GitHubOrg)
	if err != nil {
		logger.Error("github app", "err", err)
		os.Exit(1)
	}
	if !gh.Configured() {
		logger.Warn("GitHub App not configured; an admin must complete /setup/github")
	}

	prov, err := deploy.NewProvisioner(ctx, cfg, clients)
	if err != nil {
		logger.Error("database provisioner", "err", err)
		os.Exit(1)
	}

	dep := deploy.New(cfg, st, gh, clients, prov, logger)
	eg := egress.New(cfg, st, clients, logger)
	if err := dep.EnsureAuth(ctx); err != nil {
		logger.Warn("sign-in gating setup failed; apps cannot require sign-in until fixed", "err", err)
	}
	sessions := auth.NewSessions(cfg.SessionSecret, !cfg.Local)
	google := auth.NewGoogle(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.PublicURL, cfg.AllowedEmailDomain, cfg.AdminEmails, sessions, st, logger)

	deps := httpserver.Deps{
		Store:  st,
		Deploy: dep,
		Egress: eg,
		GitHub: gh,
		Google: google,
		Ready: func() error {
			c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return st.Ping(c)
		},
	}
	if clients != nil {
		deps.SetupSSM = clients.SSM
	}
	srv := httpserver.New(cfg, logger, deps)

	go dep.Run(ctx, 10*time.Second)
	// Re-assert the Dex OAuth client on a timer so a lone Dex restart (it uses
	// in-memory storage) self-heals without a control-plane restart.
	go dep.SyncAuthLoop(ctx, 2*time.Minute)
	// Drop SQL console statement text from audit_log once it is older than
	// store.AuditSQLRetention; the rest of the row stays.
	go st.RunAuditRetention(ctx, logger, 6*time.Hour)
	// Record each app's task addresses so egress logs can be attributed later.
	go eg.TrackLoop(ctx, time.Minute)
	// Follow scheduled-job tasks to their end and stop any that outlive their limit.
	go dep.WatchJobs(ctx, 30*time.Second)

	httpSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		logger.Info("control plane listening", "addr", httpSrv.Addr, "stage", cfg.Stage, "publicUrl", cfg.PublicURL, "aws", clients != nil, "github", gh.Configured())
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	}
	logger.Info("control plane stopped")
}

// probe is the container health check: distroless images have no wget.
func probe() int {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%s/healthz", port))
	if err != nil || resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
