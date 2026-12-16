package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/jsii-runtime-go"

	"airstrip/infra/internal/config"
	"airstrip/infra/internal/stacks"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	app := awscdk.NewApp(nil)

	core := config.CoreConfig{
		AppName:     config.PlatformNameFromEnv(),
		ProductName: config.ProductNameFromEnv(),
		Stage:       config.StageFromEnv(),
		Env:         config.CdkEnvFromEnv(),
		BaseDomain:  config.BaseDomainFromEnv(),
		CertArn:     config.CertArnFromEnv(),
	}

	tags := &map[string]*string{
		"platform": jsii.String(core.AppName),
		"stage":    jsii.String(core.Stage),
	}
	stackProps := func() awscdk.StackProps {
		return awscdk.StackProps{Env: core.Env, Tags: tags}
	}

	net := stacks.NewNetworkStack(app, core.StackName("network"), &stacks.NetworkStackProps{
		StackProps: stackProps(),
		Core:       core,
	})

	// One cost alarm for the whole account. BUDGET_EMAILS is a comma list;
	// BUDGET_MONTHLY_USD defaults to a line that fits the platform floor plus
	// a couple of dozen apps.
	budget := 250.0
	if v, err := strconv.ParseFloat(os.Getenv("BUDGET_MONTHLY_USD"), 64); err == nil && v > 0 {
		budget = v
	}
	var emails []string
	for _, e := range strings.Split(os.Getenv("BUDGET_EMAILS"), ",") {
		if e = strings.TrimSpace(e); e != "" {
			emails = append(emails, e)
		}
	}
	billing := stacks.NewBillingStack(app, core.StackName("billing"), &stacks.BillingStackProps{
		StackProps: stackProps(),
		Core:       core,
		MonthlyUSD: budget,
		Emails:     emails,
	})

	platform := stacks.NewPlatformStack(app, core.StackName("platform"), &stacks.PlatformStackProps{
		UsageAlerts: billing.Topic,
		StackProps:  stackProps(),
		Core:        core,
		Vpc:         net.Vpc,
	})

	data := stacks.NewDataStack(app, core.StackName("data"), &stacks.DataStackProps{
		StackProps: stackProps(),
		Core:       core,
		Vpc:        net.Vpc,
	})

	_ = stacks.NewBastionStack(app, core.StackName("bastion"), &stacks.BastionStackProps{
		StackProps: stackProps(),
		Core:       core,
		Vpc:        net.Vpc,
	})

	// CI trust: the GitHub repository that holds this platform. Both must be
	// given explicitly; there is no default owner to trust.
	if org, repo := os.Getenv("GITHUB_ORG"), os.Getenv("GITHUB_REPO"); org != "" && repo != "" {
		_ = stacks.NewOidcStack(app, core.StackName("oidc"), &stacks.OidcStackProps{
			StackProps:   stackProps(),
			Core:         core,
			GitHubOrg:    org,
			GitHubRepo:   repo,
			GitHubBranch: "main",
		})
	} else {
		fmt.Fprintln(os.Stderr, "GITHUB_ORG and GITHUB_REPO not both set: skipping the oidc stack (CI cannot deploy without it)")
	}

	// The wildcard certificate is requested here and validated by a CNAME at
	// your DNS provider; the first deploy pauses on this stack until that exists.
	// CERT_ARN imports an already-issued certificate instead.
	if core.CertArn == "" {
		cert := stacks.NewCertStack(app, core.StackName("cert"), &stacks.CertStackProps{
			StackProps: stackProps(),
			Core:       core,
		})
		core.CertArn = cert.CertificateArn
	} else {
		fmt.Fprintln(os.Stderr, "CERT_ARN set: importing an existing certificate instead of requesting one")
	}

	edge := stacks.NewEdgeStack(app, core.StackName("edge"), &stacks.EdgeStackProps{
		StackProps: stackProps(),
		Core:       core,
		Vpc:        net.Vpc,
	})

	// The front door (docs/adr/0001): one connection group the wildcard CNAME
	// points at and a multi-tenant distribution per runtime. CDN_ENABLED
	// (default true) turns it off for a platform that only runs containers
	// behind the load balancer as before.
	// Telemetry: the platform's own backend (OpenObserve, the telemetry
	// stack, one Fargate task on S3 and the platform Postgres) unless
	// OTEL_ENDPOINT names a hosted one. TELEMETRY_ENABLED=false turns both
	// off.
	telemetryEnabled := envOr("TELEMETRY_ENABLED", "true") == "true" && os.Getenv("OTEL_ENDPOINT") == ""

	var cdn *stacks.CdnStack
	if envOr("CDN_ENABLED", "true") == "true" {
		cdn = stacks.NewCdnStack(app, core.StackName("cdn"), &stacks.CdnStackProps{
			StackProps:        stackProps(),
			Core:              core,
			AlbDnsName:        *edge.Alb.LoadBalancerDnsName(),
			PlatformFilesPath: envOr("PLATFORM_FILES_PATH", "../builder/serverless"),
			DexEnabled:        envOr("DEX_ENABLED", "false") == "true",
			TelemetryEnabled:  telemetryEnabled,
		})
	}

	buildProps := &stacks.BuildStackProps{
		StackProps:    stackProps(),
		Core:          core,
		BuildspecPath: envOr("BUILDSPEC_PATH", "../builder/buildspec.yml"),
	}
	if cdn != nil {
		buildProps.SitesBucket = cdn.SitesBucket
	}
	build := stacks.NewBuildStack(app, core.StackName("build"), buildProps)

	// The self-hosted Dex OIDC broker that fronts Google for gated apps. It is
	// the single Google OAuth client, so Google only ever needs one redirect
	// URI. The control plane keeps its one client's redirect-URI list in sync.
	// DEX_ALLOWED_DOMAIN (optional) restricts app sign-in to one Google
	// Workspace domain.
	// DEX_ENABLED (default false) creates the stack at all: app sign-in is
	// behind the app-sign-in-gating feature flag, off by default, so the
	// broker (one always-on task) only exists when an operator turns it on.
	cp := &stacks.ControlPlaneStackProps{}
	if envOr("DEX_ENABLED", "false") == "true" {
		dex := stacks.NewDexStack(app, core.StackName("dex"), &stacks.DexStackProps{
			StackProps:      stackProps(),
			Core:            core,
			Vpc:             net.Vpc,
			Cluster:         platform.Cluster,
			HttpsListener:   edge.HttpsListener,
			AlbSecurityGrp:  edge.AlbSecurityGroup,
			Namespace:       platform.Namespace,
			ImageTag:        envOr("IMAGE_TAG", "latest"),
			AllowedEmailDom: os.Getenv("DEX_ALLOWED_DOMAIN"),
		})
		cp.DexIssuer = dex.Issuer
		cp.DexClientID = dex.ClientID
		cp.DexClientSecretArn = *dex.ClientSecret.SecretArn()
		cp.DexClientSecret = dex.ClientSecret
		cp.DexGRPCEndpoint = dex.GRPCEndpoint
		cp.DexSecurityGroupId = *dex.SecurityGroup.SecurityGroupId()
	}

	// PgBouncer in front of the shared Postgres. Every app's DATABASE_URL
	// points here. The control plane issues its TLS certificate and login at
	// boot, so this stack deploys after the control plane.
	pooler := stacks.NewPoolerStack(app, core.StackName("pooler"), &stacks.PoolerStackProps{
		StackProps:        stackProps(),
		Core:              core,
		Vpc:               net.Vpc,
		VpcCidr:           net.VpcCidr,
		Cluster:           platform.Cluster,
		Namespace:         platform.Namespace,
		DbSecurityGroupId: *data.DbSecurityGroup.SecurityGroupId(),
		DbHost:            data.Host,
		DbPort:            data.Port,
		ImageTag:          envOr("IMAGE_TAG", "latest"),
	})

	cp.StackProps = stackProps()
	cp.Core = core
	cp.Vpc = net.Vpc
	cp.Cluster = platform.Cluster
	cp.JobUsageQueue = platform.JobUsageQueue
	cp.HttpsListener = edge.HttpsListener
	cp.AlbSecurityGrp = edge.AlbSecurityGroup
	cp.DbSecurityGroupId = *data.DbSecurityGroup.SecurityGroupId()
	cp.DbSecretArn = data.SecretArn
	cp.DbHost = data.Host
	cp.DbPort = data.Port
	cp.BuildProject = *build.Project.ProjectName()
	cp.BuildLogGroup = build.LogGroupName
	cp.ImageTag = envOr("IMAGE_TAG", "latest")
	cp.OperatorLogins = os.Getenv("OPERATOR_GITHUB_LOGINS")
	cp.OtelEndpoint = os.Getenv("OTEL_ENDPOINT")
	if telemetryEnabled {
		cp.OtelEndpoint = stacks.TelemetryOTLPEndpoint(core)
		cp.TelemetryHost = stacks.TelemetryHost(core)
	}
	cp.FlowLogGroup = net.FlowLogGroup
	cp.DnsLogGroup = net.DnsLogGroup
	cp.VpcCidr = net.VpcCidr
	cp.PoolerHost = pooler.Host
	cp.PoolerPort = pooler.Port
	cp.Cdn = cdn
	cp.BillingEnv = map[string]string{
		"PRICE_STANDARD_256_USD":        os.Getenv("PRICE_STANDARD_256_USD"),
		"PRICE_STANDARD_512_USD":        os.Getenv("PRICE_STANDARD_512_USD"),
		"PRICE_STANDARD_1024_USD":       os.Getenv("PRICE_STANDARD_1024_USD"),
		"PRICE_RELIABLE_256_USD":        os.Getenv("PRICE_RELIABLE_256_USD"),
		"PRICE_RELIABLE_512_USD":        os.Getenv("PRICE_RELIABLE_512_USD"),
		"PRICE_RELIABLE_1024_USD":       os.Getenv("PRICE_RELIABLE_1024_USD"),
		"PRICE_RELIABLE_SERVERLESS_USD": os.Getenv("PRICE_RELIABLE_SERVERLESS_USD"),
		"BILLING_MINIMUM_USD":           os.Getenv("BILLING_MINIMUM_USD"),
	}
	controlPlane := stacks.NewControlPlaneStack(app, core.StackName("control-plane"), cp)
	pooler.AddDependency(controlPlane.Stack, jsii.String("the control plane writes the pooler's credential and certificate at boot"))

	// The telemetry backend reads the login and database the control plane
	// issued at boot, so it deploys after the control plane, like the pooler.
	if telemetryEnabled {
		retention := 30
		if v, err := strconv.Atoi(os.Getenv("TELEMETRY_RETENTION_DAYS")); err == nil && v >= 3 {
			retention = v
		}
		telemetry := stacks.NewTelemetryStack(app, core.StackName("telemetry"), &stacks.TelemetryStackProps{
			StackProps:        stackProps(),
			Core:              core,
			Vpc:               net.Vpc,
			VpcCidr:           net.VpcCidr,
			Cluster:           platform.Cluster,
			HttpsListener:     edge.HttpsListener,
			AlbSecurityGrp:    edge.AlbSecurityGroup,
			Namespace:         platform.Namespace,
			DbSecurityGroupId: *data.DbSecurityGroup.SecurityGroupId(),
			ImageTag:          envOr("OPENOBSERVE_VERSION", "v0.92.2"),
			RetentionDays:     retention,
		})
		telemetry.AddDependency(controlPlane.Stack, jsii.String("the control plane issues the telemetry backend's login and metadata database at boot"))
	}

	app.Synth(nil)
}
