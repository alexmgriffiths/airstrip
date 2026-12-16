// Command api is the control plane.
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
	"strings"
	"syscall"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/awsx"
	"airstrip/api/internal/billing"
	"airstrip/api/internal/config"
	"airstrip/api/internal/dbguard"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/domains"
	"airstrip/api/internal/egress"
	"airstrip/api/internal/features"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/httpserver"
	"airstrip/api/internal/provision"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the local /healthz and exit (used by the container health check)")
	flag.Parse()
	if *healthcheck {
		os.Exit(probe())
	}

	stdout := slog.NewJSONHandler(os.Stdout, nil)
	logger := slog.New(stdout)
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// AWS clients: always in AWS, opt-in locally. Made before telemetry
	// starts because the self-hosted backend's login is issued from here.
	var clients *awsx.Clients
	if cfg.AWSConfigured() {
		clients, err = awsx.Load(ctx, cfg.AWSRegion)
		if err != nil {
			logger.Error("aws", "err", err)
			os.Exit(1)
		}
	}
	// The self-hosted telemetry backend (the infra telemetry stack) signs
	// the control plane in with a root password the control plane itself
	// issues into SSM, once; the exporters carry it as basic auth. A failure
	// here leaves telemetry off for this boot, never the platform.
	if cfg.TelemetryHost != "" && clients != nil {
		names := telemetry.NamesUnder(cfg.SSMTelemetryRoot)
		if pw, err := telemetry.EnsureRootPassword(ctx, clients.SSM, names, map[string]string{"platform": cfg.PlatformName, "stage": cfg.Stage}); err != nil {
			logger.Warn("telemetry: root login could not be issued; telemetry off for this boot", "err", err)
			_ = os.Unsetenv("OTEL_EXPORTER_OTLP_ENDPOINT")
		} else {
			_ = os.Setenv("OTEL_EXPORTER_OTLP_HEADERS", telemetry.BasicAuthHeader(cfg.TelemetryRootEmail(), pw))
		}
	}

	// Traces, metrics and logs over OTLP when OTEL_EXPORTER_OTLP_ENDPOINT is
	// set; no-op otherwise. Every log line from here on carries the span it
	// was written in, on stdout and in the tracing backend.
	otelShutdown, err := telemetry.Init(ctx, telemetry.Config{
		ServiceName: cfg.PlatformName + "-control-plane",
		Version:     cfg.ImageTag,
		Environment: cfg.Stage,
		Log:         logger,
	})
	if err != nil {
		logger.Error("telemetry", "err", err)
		os.Exit(1)
	}
	logger = slog.New(telemetry.NewLogHandler(stdout))
	slog.SetDefault(logger)

	if clients != nil {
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

	if clients != nil {
		// The edge's key-value store, once the cdn stack has published its ARN.
		clients.WithKeyValues(cfg.CDNKeyValueStoreArn)
		if !cfg.EdgeConfigured() {
			logger.Warn("edge not configured; static and serverless apps are unavailable, every app runs as a container")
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

	// The control plane's own hostname label can never be an app name.
	domain.ReserveName(cfg.PlatformName)
	gh, err := ghapp.New(cfg.GitHubAppID, cfg.GitHubAppPrivateKey)
	if err != nil {
		logger.Error("github app", "err", err)
		os.Exit(1)
	}
	gh.SettingsFile = cfg.RepoConfigFile()
	if !gh.Configured() {
		logger.Warn("GitHub App not configured; an operator must complete /setup/github")
	}

	prov, err := deploy.NewProvisioner(ctx, cfg, clients)
	if err != nil {
		logger.Error("database provisioner", "err", err)
		os.Exit(1)
	}

	// Feature flags: defaults from the registry, FEATURE_FLAGS on top; in
	// AWS the SSM parameter is re-read every minute so a flip needs no restart.
	// With OFREP_URL set (Flipt in the local docker-compose setup) that
	// server is the provider instead and every evaluation asks it.
	fcfg := features.Config{Overrides: cfg.FeatureFlags, Interval: time.Minute, OFREPURL: cfg.OFREPURL, OFREPHeaders: cfg.OFREPHeaders, Log: logger}
	if clients != nil && !cfg.Local {
		name := cfg.SSMControlPlaneRoot + "/FEATURE_FLAGS"
		fcfg.Source = func(ctx context.Context) (string, error) {
			v, err := clients.SSM.GetSecure(ctx, name)
			if errors.Is(err, awsx.ErrNotFound) {
				return "", nil
			}
			return v, err
		}
	}
	if err := features.Init(ctx, fcfg); err != nil {
		logger.Error("feature flags", "err", err)
		os.Exit(1)
	}

	dep := deploy.New(cfg, st, gh, clients, prov, logger)
	// Billing: a card per workspace with Stripe, metered task-hours and a
	// monthly cap. Without Stripe keys the gate is off and the page says so.
	bill := billing.New(cfg, st, logger)
	prices, err := billing.ConfiguredUnitPrices(cfg)
	if err == nil {
		err = st.ConfigureBillingContract(ctx, float64(cfg.BillingMinimumUSD))
	}
	if err == nil {
		err = st.ConfigureUsagePrices(ctx, prices)
	}
	if err == nil {
		err = st.SeedComputeUsage(ctx)
	}
	if err != nil {
		logger.Error("initialize accounting", "err", err)
		os.Exit(1)
	}
	if cfg.BillingCollectionEnabled {
		if err := st.ConfigureCollectionStart(ctx, bill.CollectionStart); err != nil {
			logger.Error("billing collection boundary", "err", err)
			os.Exit(1)
		}
	}
	bill.ControlWorkloads = dep.ControlBillingWorkloads
	dep.Gate = billing.NewGate(bill).Hook()
	if !bill.Configured() {
		logger.Warn("billing not configured; the payment gate is off")
	}
	eg := egress.New(cfg, st, clients, logger)
	// Custom domains: tenants at the edge; the redeploy, the stack's host
	// list, the edge entries and Slack go through deploy.
	var tenants awsx.Tenants
	if clients != nil {
		tenants = clients.Tenants
	}
	dom := domains.New(cfg, st, tenants, logger)
	dom.Redeploy = func(ctx context.Context, appID string) error {
		return dep.RedeployApp(ctx, appID, "Apply domain change")
	}
	dom.TenantSpec = dep.DomainTenantSpec
	dom.Publish = dep.PublishHost
	dom.Unpublish = dep.UnpublishHost
	dom.SlackWebhook = dep.SlackWebhook
	// A workspace that cannot deploy cannot add domains either.
	dom.Gate = dep.Gate
	dep.ExtraHosts = dom.ActiveHosts
	dep.SyncDomainTenants = dom.RefreshTenants
	dep.RemoveDomainTenants = dom.RemoveTenants
	// The database guard needs the admin connection; without one there are
	// no app databases to watch.
	var guard *dbguard.Guard
	if prov != nil {
		guard = dbguard.New(prov, st, dep, dbguard.Config{VCPUs: cfg.DBVCPUs, Limits: provision.DefaultLimits, PublicURL: cfg.PublicURL}, logger)
	}
	// The connection pooler's certificate and login, and enrollment of apps
	// provisioned before it existed. The pooler tasks cannot start until the
	// material exists, so this runs before anything else.
	if err := dep.SetupPooler(ctx); err != nil {
		logger.Warn("connection pooler setup failed; apps keep connecting directly", "err", err)
	}
	// The telemetry backend's metadata database, for the same reason: its
	// task reads the connection string this writes.
	if err := dep.SetupTelemetryStore(ctx); err != nil {
		logger.Warn("telemetry backend setup failed; it cannot start until fixed", "err", err)
	}
	if err := dep.EnsureAuth(ctx); err != nil {
		logger.Warn("sign-in gating setup failed; apps cannot require sign-in until fixed", "err", err)
	}
	// Apps from before per-workspace installations adopt their workspace's
	// one; bare installation rows get their account details.
	dep.SyncInstallations(ctx)
	// Secure cookies follow the address, not the stage: local over a tunnel is
	// https and should get them; plain-http local dev cannot.
	sessions := auth.NewSessions(cfg.SessionSecret, strings.HasPrefix(cfg.PublicURL, "https://"))
	signIn := auth.NewGitHub(cfg.GitHubClientID, cfg.GitHubClientSecret, cfg.PublicURL, cfg.OperatorGitHubLogins, sessions, st, logger)
	if !signIn.Configured() {
		logger.Warn("sign-in not configured; /setup/github is open until the GitHub App exists")
	}

	deps := httpserver.Deps{
		Store:    st,
		Deploy:   dep,
		Egress:   eg,
		Domains:  dom,
		Guard:    guard,
		Billing:  bill,
		GitHub:   gh,
		SignIn:   signIn,
		Sessions: sessions,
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

	// Apps provisioned before the database limits changed get the current
	// values on their role.
	go dep.ReconcileDatabaseLimits(ctx)
	// Every app hostname is a tenant at the edge; apps from before it get one.
	go dep.ReconcileTenants(ctx)
	// Three seconds: each state change of a deployment (build started,
	// build finished, rollout started) waits for a tick, and a static site
	// is meant to be live within seconds of its build. A tick is one
	// Postgres query and one status call per deployment in flight.
	go dep.Run(ctx, 3*time.Second)
	go dep.RunRetention(ctx)
	go dep.RunUsageCollection(ctx)
	go dep.RunJobUsage(ctx)
	go bill.Run(ctx)
	go bill.RunCollection(ctx)
	// Advance durable compute intervals.
	go (&billing.Meter{Store: st, Log: logger}).Run(ctx)
	// Re-assert the Dex OAuth client on a timer so a lone Dex restart (it uses
	// in-memory storage) self-heals without a control-plane restart.
	go dep.SyncAuthLoop(ctx, 2*time.Minute)
	// Drop SQL console statement text from audit_log once it is older than
	// store.AuditSQLRetention; the rest of the row stays.
	go st.RunAuditRetention(ctx, logger, 6*time.Hour)
	// Record each app's task addresses so egress logs can be attributed later.
	go eg.TrackLoop(ctx, time.Minute)
	// Move custom domains from requested to routed as their certificates are issued.
	go dom.Run(ctx)
	// Follow scheduled-job tasks to their end and stop any that outlive their limit.
	go dep.WatchJobs(ctx, 30*time.Second)
	// Watch the shared database and step in when one app is hurting it.
	if guard != nil {
		go guard.Run(ctx, 30*time.Second)
	}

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
	if err := otelShutdown(shutdownCtx); err != nil {
		logger.Warn("telemetry flush failed", "err", err)
	}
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
