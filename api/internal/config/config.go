// Package config loads control-plane configuration from the environment.
//
// Non-secret values arrive as plain environment variables set by the CDK
// control-plane stack. Secret values are injected by ECS from SSM
// SecureString parameters under /{platform}/{stage}/control-plane/* — they are
// never read from files and never committed. Locally, export them in your
// shell (see .env.example).
package config

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultPlatformName and DefaultProductName apply when PLATFORM_NAME and
// PRODUCT_NAME are unset; the infra stacks use the same defaults.
const (
	DefaultPlatformName = "airstrip"
	DefaultProductName  = "Airstrip"
)

type Config struct {
	// Runtime
	Port      string
	Stage     string // "sandbox" in AWS, "local" on a laptop
	Local     bool   // true when Stage == "local"; relaxes required checks
	PublicURL string // externally visible origin, used for OAuth callbacks
	StaticDir string // built web/ bundle to serve; "" disables

	// Platform identity
	// PlatformName is the slug (PLATFORM_NAME) every AWS name, SSM root, the
	// in-container env var prefix ({PREFIX}_APP, {PREFIX}_URL) and the repo
	// config file ({platform}.json) derive from. ProductName (PRODUCT_NAME)
	// is the display name people see. Both are set by the control-plane
	// stack from the same values the infra reads.
	PlatformName string
	// ImageTag is the build the binary came from (IMAGE_TAG, the commit sha
	// in CI); it becomes service.version in telemetry.
	ImageTag     string
	ProductName  string
	BaseDomain   string // apps live at {app}.{BaseDomain}
	AWSRegion    string
	AWSAccountID string // derived from ECRRegistry

	// Control-plane persistence (its own database on the shared instance).
	// Either DatabaseURL (local) or DBSecretArn + DBHost/Port/Name (AWS).
	DatabaseURL      string
	AdminDatabaseURL string // local only: admin connection for provisioning app DBs
	DBSecretArn      string
	DBHost           string
	DBPort           string
	DBName           string
	// DBVCPUs is how many cores the shared instance has; the database guard
	// reads an app's CPU share against it.
	DBVCPUs int
	// PoolerHost/PoolerPort: the connection pooler apps connect through;
	// empty means apps connect straight to the instance. SSMPoolerRoot holds
	// its certificate and login.
	PoolerHost    string
	PoolerPort    int
	SSMPoolerRoot string
	// TelemetryHost is the self-hosted telemetry backend's in-VPC name
	// (the infra telemetry stack); empty means a hosted backend, or none.
	// SSMTelemetryRoot holds the login and metadata database string the
	// control plane issues for it at boot.
	TelemetryHost    string
	SSMTelemetryRoot string

	// GitHub App. Its OAuth client is also how people sign in.
	GitHubAppID         string
	GitHubAppPrivateKey string // PEM, from SSM
	GitHubWebhookSecret string // from SSM
	GitHubClientID      string // the App's OAuth client id, from SSM
	GitHubClientSecret  string // from SSM

	// Sign-in
	OperatorGitHubLogins []string // GitHub logins that become operators on sign-in
	SessionSecret        string   // from SSM; signs the session cookie

	// Build + deploy wiring (all published by the CDK stacks)
	CodeBuildProject  string
	BuildLogGroup     string
	ECRRegistry       string // {account}.dkr.ecr.{region}.amazonaws.com
	ECSClusterARN     string
	JobUsageQueueURL  string
	ECSCluster        string
	VpcID             string
	PrivateSubnetIDs  []string
	AlbListenerArn    string
	AlbSgID           string
	DbSgID            string
	AppStackRoleArn   string
	SSMAppsRoot       string // /{platform}/{stage}/apps
	SSMWorkspacesRoot string // /{platform}/{stage}/workspaces; per-workspace settings such as the Slack webhook
	SSMBuildTokens    string // /{platform}/{stage}/build/tokens

	// Egress evidence for the per-app Egress tab: the VPC flow log and
	// Route 53 Resolver query log groups (network stack), and the VPC CIDR
	// so in-VPC traffic can be left out. All optional; the tab says so.
	FlowLogGroup string
	DnsLogGroup  string
	VpcCIDR      string

	// The edge (docs/adr/0001): the CloudFront front door every app hostname
	// is a tenant of. Empty means the cdn stack is not deployed: static and
	// serverless apps cannot be created, and every app is a container
	// behind the load balancer as before.
	CDNSitesBucket            string // CDN_SITES_BUCKET: static builds and serverless artifacts, under {slug}/{sha}/
	CDNKeyValueStoreArn       string // CDN_KVS_ARN: what the edge function reads per hostname
	CDNConnectionGroupID      string // CDN_CONNECTION_GROUP_ID: the entry point the wildcard CNAME points at
	CDNStaticDistribution     string // CDN_DISTRIBUTION_STATIC
	CDNServerlessDistribution string // CDN_DISTRIBUTION_SERVERLESS
	CDNContainerDistribution  string // CDN_DISTRIBUTION_CONTAINER
	CDNCertArn                string // CDN_CERT_ARN: the wildcard certificate tenants on platform hostnames use
	CDNLogGroup               string // CDN_LOG_GROUP: CloudFront access logs, for static apps' Logs and Metrics tabs
	CDNOriginSecretArn        string // CDN_ORIGIN_SECRET_ARN: legacy stack export, unused by new releases

	// Sign-in gating for apps (ALB authenticate-oidc against the self-hosted
	// Dex OIDC broker, which federates to Google). Optional.
	DexIssuer          string // https://dex.{baseDomain}
	DexClientID        string // OAuth client id shared by every gated app
	DexClientSecret    string // the same secret, so the control plane can create the Dex client
	DexClientSecretArn string // Secrets Manager ARN the per-app template references
	DexGRPCEndpoint    string // host:port of Dex's gRPC API (private network)

	// Feature flags (internal/features): FEATURE_FLAGS is a JSON object of
	// flag → bool overriding the registry's defaults. In AWS it is the SSM
	// SecureString {SSMControlPlaneRoot}/FEATURE_FLAGS, injected like the
	// other secrets and re-read on a timer.
	FeatureFlags        string
	SSMControlPlaneRoot string // /{platform}/{stage}/control-plane
	// OFREPURL: an OFREP server (Flipt, flagd, GO Feature Flag) to evaluate
	// flags against instead; Flipt in the local docker-compose setup. Empty:
	// the in-memory provider. OFREPHeaders ("key=value,key=value") go on
	// every request (an API key; X-Flipt-Namespace for Flipt).
	OFREPURL     string
	OFREPHeaders string

	// Billing (the payment gate). Both Stripe keys come from SSM
	// SecureStrings under the control-plane prefix; with either missing,
	// billing reports configured: false and the gate is off. Prices are the
	// monthly USD of one always-on task per 730 task-hours, by tier and CPU
	// size; BillingMinimumUSD is the least a workspace-month costs.
	StripeWebhookSecret      string
	BillingCollectionEnabled bool
	BillingCollectionStart   string
	BillingUsageRates        string
	StripeSecretKey          string
	StripePublishableKey     string
	PriceStandard            TierPrices
	PriceReliable            TierPrices
	// PriceReliableServerless is the monthly price of keeping a serverless
	// app warm (the reliable tier for that runtime).
	PriceReliableServerless int
	BillingMinimumUSD       int
}

// TierPrices is the monthly price of one task at each CPU size.
type TierPrices struct {
	CPU256, CPU512, CPU1024 int
}

// AuthGatingConfigured reports whether apps can be put behind sign-in
// (the Dex broker is wired in; its own identity provider credentials live
// with the Dex stack).
func (c Config) AuthGatingConfigured() bool {
	return c.DexIssuer != "" && c.DexClientID != "" && c.DexClientSecret != "" &&
		c.DexClientSecretArn != "" && c.DexGRPCEndpoint != ""
}

// BillingConfigured reports whether Stripe is wired in, which turns the
// payment gate on.
func (c Config) BillingConfigured() bool {
	return c.StripeSecretKey != "" && c.StripePublishableKey != ""
}

func Load() (Config, error) {
	stage := envOr("STAGE", "local")
	platform := envOr("PLATFORM_NAME", DefaultPlatformName)
	cfg := Config{
		Port:      envOr("PORT", "8080"),
		Stage:     stage,
		Local:     stage == "local",
		PublicURL: strings.TrimRight(envOr("PUBLIC_URL", "http://localhost:8080"), "/"),
		StaticDir: os.Getenv("STATIC_DIR"),

		PlatformName: platform,
		ImageTag:     envOr("IMAGE_TAG", "dev"),
		ProductName:  envOr("PRODUCT_NAME", DefaultProductName),
		BaseDomain:   envOr("BASE_DOMAIN", "platform.test"),
		AWSRegion:    envOr("AWS_REGION", "us-east-1"),

		DatabaseURL:      os.Getenv("DATABASE_URL"),
		AdminDatabaseURL: os.Getenv("ADMIN_DATABASE_URL"),
		DBSecretArn:      os.Getenv("DB_SECRET_ARN"),
		DBHost:           os.Getenv("DB_HOST"),
		DBPort:           envOr("DB_PORT", "5432"),
		DBName:           envOr("DB_NAME", platform),
		DBVCPUs:          envInt("DB_VCPUS", 2),
		PoolerHost:       os.Getenv("POOLER_HOST"),
		PoolerPort:       envInt("POOLER_PORT", 6432),
		SSMPoolerRoot:    envOr("SSM_POOLER_ROOT", "/"+platform+"/"+stage+"/pooler"),
		TelemetryHost:    os.Getenv("TELEMETRY_HOST"),
		SSMTelemetryRoot: envOr("SSM_TELEMETRY_ROOT", "/"+platform+"/"+stage+"/telemetry"),

		GitHubAppID:         os.Getenv("GITHUB_APP_ID"),
		GitHubAppPrivateKey: os.Getenv("GITHUB_APP_PRIVATE_KEY"),
		GitHubWebhookSecret: os.Getenv("GITHUB_WEBHOOK_SECRET"),
		GitHubClientID:      os.Getenv("GITHUB_CLIENT_ID"),
		GitHubClientSecret:  os.Getenv("GITHUB_CLIENT_SECRET"),

		OperatorGitHubLogins: splitList(os.Getenv("OPERATOR_GITHUB_LOGINS")),
		SessionSecret:        os.Getenv("SESSION_SECRET"),

		CodeBuildProject: os.Getenv("CODEBUILD_PROJECT"),
		BuildLogGroup:    os.Getenv("BUILD_LOG_GROUP"),
		ECRRegistry:      os.Getenv("ECR_REGISTRY"),
		ECSCluster:       os.Getenv("ECS_CLUSTER"),
		ECSClusterARN:    os.Getenv("ECS_CLUSTER_ARN"),
		JobUsageQueueURL: os.Getenv("JOB_USAGE_QUEUE_URL"),
		VpcID:            os.Getenv("VPC_ID"),
		PrivateSubnetIDs: splitList(os.Getenv("PRIVATE_SUBNET_IDS")),
		AlbListenerArn:   os.Getenv("ALB_LISTENER_ARN"),
		AlbSgID:          os.Getenv("ALB_SG_ID"),
		DbSgID:           os.Getenv("DB_SG_ID"),
		AppStackRoleArn:  os.Getenv("APP_STACK_ROLE_ARN"),
		FlowLogGroup:     os.Getenv("FLOW_LOG_GROUP"),
		DnsLogGroup:      os.Getenv("DNS_LOG_GROUP"),
		VpcCIDR:          os.Getenv("VPC_CIDR"),

		CDNSitesBucket:            os.Getenv("CDN_SITES_BUCKET"),
		CDNKeyValueStoreArn:       os.Getenv("CDN_KVS_ARN"),
		CDNConnectionGroupID:      os.Getenv("CDN_CONNECTION_GROUP_ID"),
		CDNStaticDistribution:     os.Getenv("CDN_DISTRIBUTION_STATIC"),
		CDNServerlessDistribution: os.Getenv("CDN_DISTRIBUTION_SERVERLESS"),
		CDNContainerDistribution:  os.Getenv("CDN_DISTRIBUTION_CONTAINER"),
		CDNCertArn:                os.Getenv("CDN_CERT_ARN"),
		CDNLogGroup:               os.Getenv("CDN_LOG_GROUP"),
		CDNOriginSecretArn:        os.Getenv("CDN_ORIGIN_SECRET_ARN"),
		SSMAppsRoot:               envOr("SSM_APPS_ROOT", "/"+platform+"/"+stage+"/apps"),
		SSMWorkspacesRoot:         envOr("SSM_WORKSPACES_ROOT", "/"+platform+"/"+stage+"/workspaces"),
		SSMBuildTokens:            envOr("SSM_BUILD_TOKENS", "/"+platform+"/"+stage+"/build/tokens"),

		DexIssuer:          os.Getenv("DEX_ISSUER"),
		DexClientID:        envOr("DEX_CLIENT_ID", platform+"-apps"),
		DexClientSecret:    os.Getenv("DEX_CLIENT_SECRET"),
		DexClientSecretArn: os.Getenv("DEX_CLIENT_SECRET_ARN"),
		DexGRPCEndpoint:    os.Getenv("DEX_GRPC_ENDPOINT"),

		FeatureFlags:        os.Getenv("FEATURE_FLAGS"),
		SSMControlPlaneRoot: envOr("SSM_CONTROL_PLANE_ROOT", "/"+platform+"/"+stage+"/control-plane"),
		OFREPURL:            strings.TrimRight(strings.TrimSpace(os.Getenv("OFREP_URL")), "/"),
		OFREPHeaders:        strings.TrimSpace(os.Getenv("OFREP_HEADERS")),

		StripeWebhookSecret:      strings.TrimSpace(os.Getenv("STRIPE_WEBHOOK_SECRET")),
		BillingCollectionEnabled: os.Getenv("BILLING_COLLECTION_ENABLED") == "true",
		BillingCollectionStart:   os.Getenv("BILLING_COLLECTION_START"),
		BillingUsageRates:        os.Getenv("BILLING_USAGE_RATES_JSON"),
		StripeSecretKey:          strings.TrimSpace(os.Getenv("STRIPE_SECRET_KEY")),
		StripePublishableKey:     strings.TrimSpace(os.Getenv("STRIPE_PUBLISHABLE_KEY")),
		PriceStandard:            TierPrices{CPU256: envInt("PRICE_STANDARD_256_USD", 7), CPU512: envInt("PRICE_STANDARD_512_USD", 15), CPU1024: envInt("PRICE_STANDARD_1024_USD", 30)},
		PriceReliable:            TierPrices{CPU256: envInt("PRICE_RELIABLE_256_USD", 25), CPU512: envInt("PRICE_RELIABLE_512_USD", 50), CPU1024: envInt("PRICE_RELIABLE_1024_USD", 100)},
		PriceReliableServerless:  envInt("PRICE_RELIABLE_SERVERLESS_USD", 11),
		BillingMinimumUSD:        envInt("BILLING_MINIMUM_USD", 20),
	}
	if i := strings.Index(cfg.ECRRegistry, ".dkr.ecr."); i > 0 {
		cfg.AWSAccountID = cfg.ECRRegistry[:i]
	}

	// Placeholder values (created by infra/scripts/bootstrap-params.sh) count
	// as unset: the platform boots and reports what still needs configuring.
	for _, v := range []*string{&cfg.GitHubAppID, &cfg.GitHubAppPrivateKey, &cfg.GitHubWebhookSecret, &cfg.GitHubClientID, &cfg.GitHubClientSecret, &cfg.StripeSecretKey, &cfg.StripePublishableKey, &cfg.StripeWebhookSecret, &cfg.FeatureFlags} {
		if strings.HasPrefix(strings.TrimSpace(*v), "PLACEHOLDER") {
			*v = ""
		}
	}

	if cfg.BillingCollectionEnabled {
		if _, err := time.Parse("2006-01-02", cfg.BillingCollectionStart); err != nil {
			return Config{}, fmt.Errorf("BILLING_COLLECTION_START must be YYYY-MM-DD: %w", err)
		}
		if !cfg.BillingConfigured() || cfg.StripeWebhookSecret == "" {
			return Config{}, fmt.Errorf("billing collection requires Stripe keys and STRIPE_WEBHOOK_SECRET")
		}
	}
	if cfg.JobUsageQueueURL != "" && (cfg.ECSClusterARN == "" || cfg.AWSAccountID == "") {
		return Config{}, fmt.Errorf("JOB_USAGE_QUEUE_URL requires ECS_CLUSTER_ARN and ECR_REGISTRY account identity")
	}
	if cfg.Local {
		// Local still needs a session secret to sign cookies; generate a
		// stable-enough default so `make api` just works.
		if cfg.SessionSecret == "" {
			cfg.SessionSecret = "local-development-session-secret-not-for-real-use"
		}
		return cfg, nil
	}

	// Infrastructure wiring is mandatory; without it nothing can deploy.
	required := map[string]string{
		"DB_SECRET_ARN":      cfg.DBSecretArn,
		"DB_HOST":            cfg.DBHost,
		"SESSION_SECRET":     cfg.SessionSecret,
		"CODEBUILD_PROJECT":  cfg.CodeBuildProject,
		"BUILD_LOG_GROUP":    cfg.BuildLogGroup,
		"ECR_REGISTRY":       cfg.ECRRegistry,
		"ECS_CLUSTER":        cfg.ECSCluster,
		"VPC_ID":             cfg.VpcID,
		"ALB_LISTENER_ARN":   cfg.AlbListenerArn,
		"ALB_SG_ID":          cfg.AlbSgID,
		"DB_SG_ID":           cfg.DbSgID,
		"APP_STACK_ROLE_ARN": cfg.AppStackRoleArn,
		"PUBLIC_URL":         cfg.PublicURL,
	}
	var missing []string
	for k, v := range required {
		if strings.TrimSpace(v) == "" || strings.HasPrefix(v, "PLACEHOLDER") {
			missing = append(missing, k)
		}
	}
	if len(cfg.PrivateSubnetIDs) == 0 {
		missing = append(missing, "PRIVATE_SUBNET_IDS")
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return cfg, fmt.Errorf("missing required configuration: %s", strings.Join(missing, ", "))
	}
	if len(cfg.SessionSecret) < 32 {
		return cfg, errors.New("SESSION_SECRET must be at least 32 bytes")
	}
	// The GitHub App (and with it sign-in) may be absent on first boot:
	// sign-in answers 503 and /setup/github creates the App.
	return cfg, nil
}

// TelemetryRootEmail is the self-hosted telemetry backend's root login,
// fixed by the infra telemetry stack (stacks.TelemetryRootEmail).
func (c Config) TelemetryRootEmail() string { return "telemetry@" + c.BaseDomain }

// EdgeConfigured reports whether the CloudFront front door exists: tenants
// per hostname, and the static and serverless runtimes.
func (c Config) EdgeConfigured() bool {
	return c.CDNSitesBucket != "" && c.CDNKeyValueStoreArn != "" && c.CDNConnectionGroupID != "" &&
		c.CDNStaticDistribution != "" && c.CDNServerlessDistribution != "" && c.CDNContainerDistribution != "" && c.CDNCertArn != ""
}

// AlbOriginHost is the name the edge reaches the load balancer by: a
// record the operator points at the ALB, covered by the wildcard
// certificate so the edge can verify it whatever Host it forwards.
func (c Config) AlbOriginHost() string { return "alb." + c.BaseDomain }

// GitHubConfigured reports whether the GitHub App credentials are present.
func (c Config) GitHubConfigured() bool {
	return c.GitHubAppID != "" && c.GitHubAppPrivateKey != ""
}

// SignInConfigured reports whether the App's OAuth client is present, which
// is what sign-in needs.
func (c Config) SignInConfigured() bool {
	return c.GitHubClientID != "" && c.GitHubClientSecret != ""
}

// AWSConfigured reports whether deploys can actually run.
func (c Config) AWSConfigured() bool {
	return !c.Local || os.Getenv("LOCAL_AWS") == "1"
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v > 0 {
		return v
	}
	return fallback
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// EnvPrefix is the upper-cased platform slug: the prefix of the variables
// every app container gets ({PREFIX}_APP, {PREFIX}_URL).
func (c Config) EnvPrefix() string { return EnvPrefixFor(c.PlatformName) }

// EnvPrefixFor derives the in-container env var prefix from a platform slug.
func EnvPrefixFor(platform string) string { return strings.ToUpper(platform) }

// RepoConfigFile is the name of the settings file read from a repository's
// root: {platform}.json.
func (c Config) RepoConfigFile() string { return c.PlatformName + ".json" }
