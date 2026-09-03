// Package config loads control-plane configuration from the environment.
//
// Non-secret values arrive as plain environment variables set by the CDK
// control-plane stack. Secret values are injected by ECS from SSM
// SecureString parameters under /runway/{stage}/control-plane/* — they are
// never read from files and never committed. Locally, export them in your
// shell (see .env.example).
package config

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

type Config struct {
	// Runtime
	Port      string
	Stage     string // "sandbox" in AWS, "local" on a laptop
	Local     bool   // true when Stage == "local"; relaxes required checks
	PublicURL string // externally visible origin, used for OAuth callbacks
	StaticDir string // built web/ bundle to serve; "" disables

	// Platform identity
	PlatformName string // "runway"; must match infra/internal/config.PlatformName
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

	// GitHub App
	GitHubAppID         string
	GitHubAppPrivateKey string // PEM, from SSM
	GitHubWebhookSecret string // from SSM
	GitHubOrg           string // only repos in this org may be deployed

	// Google SSO
	GoogleClientID     string
	GoogleClientSecret string // from SSM
	AllowedEmailDomain string
	AdminEmails        []string // always admins
	SessionSecret      string   // from SSM; signs the session cookie

	// Build + deploy wiring (all published by the CDK stacks)
	CodeBuildProject string
	BuildLogGroup    string
	ECRRegistry      string // {account}.dkr.ecr.{region}.amazonaws.com
	ECSCluster       string
	VpcID            string
	PrivateSubnetIDs []string
	AlbListenerArn   string
	AlbSgID          string
	DbSgID           string
	AppStackRoleArn  string
	SSMAppsRoot      string // /runway/sandbox/apps
	SSMBuildTokens   string // /runway/sandbox/build/tokens

	// Egress evidence for the per-app Egress tab: the VPC flow log and
	// Route 53 Resolver query log groups (network stack), and the VPC CIDR
	// so in-VPC traffic can be left out. All optional; the tab says so.
	FlowLogGroup string
	DnsLogGroup  string
	VpcCIDR      string

	// Sign-in gating for apps (ALB authenticate-oidc against the self-hosted
	// Dex OIDC broker, which federates to Google). Optional.
	DexIssuer          string // https://dex.{baseDomain}
	DexClientID        string // OAuth client id shared by every gated app
	DexClientSecret    string // the same secret, so the control plane can create the Dex client
	DexClientSecretArn string // Secrets Manager ARN the per-app template references
	DexGRPCEndpoint    string // host:port of Dex's gRPC API (private network)
}

// AuthGatingConfigured reports whether apps can be put behind Google sign-in.
func (c Config) AuthGatingConfigured() bool {
	return c.DexIssuer != "" && c.DexClientID != "" && c.DexClientSecret != "" &&
		c.DexClientSecretArn != "" && c.DexGRPCEndpoint != "" &&
		c.GoogleClientID != "" && c.GoogleClientSecret != ""
}

func Load() (Config, error) {
	stage := envOr("STAGE", "local")
	platform := envOr("PLATFORM_NAME", "runway")
	cfg := Config{
		Port:      envOr("PORT", "8080"),
		Stage:     stage,
		Local:     stage == "local",
		PublicURL: strings.TrimRight(envOr("PUBLIC_URL", "http://localhost:8080"), "/"),
		StaticDir: os.Getenv("STATIC_DIR"),

		PlatformName: platform,
		BaseDomain:   envOr("BASE_DOMAIN", "sandbox.fufild.com"),
		AWSRegion:    envOr("AWS_REGION", "us-east-1"),

		DatabaseURL:      os.Getenv("DATABASE_URL"),
		AdminDatabaseURL: os.Getenv("ADMIN_DATABASE_URL"),
		DBSecretArn:      os.Getenv("DB_SECRET_ARN"),
		DBHost:           os.Getenv("DB_HOST"),
		DBPort:           envOr("DB_PORT", "5432"),
		DBName:           envOr("DB_NAME", platform),

		GitHubAppID:         os.Getenv("GITHUB_APP_ID"),
		GitHubAppPrivateKey: os.Getenv("GITHUB_APP_PRIVATE_KEY"),
		GitHubWebhookSecret: os.Getenv("GITHUB_WEBHOOK_SECRET"),
		GitHubOrg:           envOr("GITHUB_ORG", "fufild"),

		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		AllowedEmailDomain: envOr("ALLOWED_EMAIL_DOMAIN", "fufild.com"),
		AdminEmails:        splitList(os.Getenv("ADMIN_EMAILS")),
		SessionSecret:      os.Getenv("SESSION_SECRET"),

		CodeBuildProject: os.Getenv("CODEBUILD_PROJECT"),
		BuildLogGroup:    os.Getenv("BUILD_LOG_GROUP"),
		ECRRegistry:      os.Getenv("ECR_REGISTRY"),
		ECSCluster:       os.Getenv("ECS_CLUSTER"),
		VpcID:            os.Getenv("VPC_ID"),
		PrivateSubnetIDs: splitList(os.Getenv("PRIVATE_SUBNET_IDS")),
		AlbListenerArn:   os.Getenv("ALB_LISTENER_ARN"),
		AlbSgID:          os.Getenv("ALB_SG_ID"),
		DbSgID:           os.Getenv("DB_SG_ID"),
		AppStackRoleArn:  os.Getenv("APP_STACK_ROLE_ARN"),
		FlowLogGroup:     os.Getenv("FLOW_LOG_GROUP"),
		DnsLogGroup:      os.Getenv("DNS_LOG_GROUP"),
		VpcCIDR:          os.Getenv("VPC_CIDR"),
		SSMAppsRoot:      envOr("SSM_APPS_ROOT", "/"+platform+"/"+stage+"/apps"),
		SSMBuildTokens:   envOr("SSM_BUILD_TOKENS", "/"+platform+"/"+stage+"/build/tokens"),

		DexIssuer:          os.Getenv("DEX_ISSUER"),
		DexClientID:        envOr("DEX_CLIENT_ID", "runway-apps"),
		DexClientSecret:    os.Getenv("DEX_CLIENT_SECRET"),
		DexClientSecretArn: os.Getenv("DEX_CLIENT_SECRET_ARN"),
		DexGRPCEndpoint:    os.Getenv("DEX_GRPC_ENDPOINT"),
	}
	if i := strings.Index(cfg.ECRRegistry, ".dkr.ecr."); i > 0 {
		cfg.AWSAccountID = cfg.ECRRegistry[:i]
	}

	if cfg.Local {
		// Local still needs a session secret to sign cookies; generate a
		// stable-enough default so `make api` just works.
		if cfg.SessionSecret == "" {
			cfg.SessionSecret = "local-development-session-secret-not-for-real-use"
		}
		return cfg, nil
	}

	// Placeholder values (created by infra/scripts/bootstrap-params.sh) count
	// as unset: the platform boots and reports what still needs configuring.
	for _, v := range []*string{&cfg.GitHubAppID, &cfg.GitHubAppPrivateKey, &cfg.GitHubWebhookSecret, &cfg.GoogleClientID, &cfg.GoogleClientSecret} {
		if strings.HasPrefix(strings.TrimSpace(*v), "PLACEHOLDER") {
			*v = ""
		}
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
	// Google SSO and the GitHub App may be absent on first boot: sign-in
	// answers 503 and /setup/github creates the app once an admin exists.
	return cfg, nil
}

// GitHubConfigured reports whether the GitHub App credentials are present.
func (c Config) GitHubConfigured() bool {
	return c.GitHubAppID != "" && c.GitHubAppPrivateKey != ""
}

// AWSConfigured reports whether deploys can actually run.
func (c Config) AWSConfigured() bool {
	return !c.Local || os.Getenv("RUNWAY_LOCAL_AWS") == "1"
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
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
