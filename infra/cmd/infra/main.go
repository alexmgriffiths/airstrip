package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/jsii-runtime-go"

	"runway/infra/internal/config"
	"runway/infra/internal/stacks"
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
		AppName:    config.PlatformName,
		Stage:      config.StageFromEnv(),
		Env:        config.CdkEnvFromEnv(),
		BaseDomain: config.BaseDomainFromEnv(),
		CertArn:    config.CertArnFromEnv(),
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

	platform := stacks.NewPlatformStack(app, core.StackName("platform"), &stacks.PlatformStackProps{
		StackProps: stackProps(),
		Core:       core,
		Vpc:        net.Vpc,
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
	_ = stacks.NewBillingStack(app, core.StackName("billing"), &stacks.BillingStackProps{
		StackProps: stackProps(),
		Core:       core,
		MonthlyUSD: budget,
		Emails:     emails,
	})

	_ = stacks.NewOidcStack(app, core.StackName("oidc"), &stacks.OidcStackProps{
		StackProps:   stackProps(),
		Core:         core,
		GitHubOrg:    envOr("GITHUB_ORG", "fufild"),
		GitHubRepo:   envOr("GITHUB_REPO", core.AppName),
		GitHubBranch: "main",
	})

	build := stacks.NewBuildStack(app, core.StackName("build"), &stacks.BuildStackProps{
		StackProps:    stackProps(),
		Core:          core,
		BuildspecPath: envOr("BUILDSPEC_PATH", "../builder/buildspec.yml"),
	})

	// The wildcard certificate is requested here and validated by a CNAME in
	// Cloudflare; the first deploy pauses on this stack until that exists.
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

	// The self-hosted Dex OIDC broker that fronts Google for gated apps. It is
	// the single Google OAuth client, so Google only ever needs one redirect
	// URI. The control plane keeps its one client's redirect-URI list in sync.
	dex := stacks.NewDexStack(app, core.StackName("dex"), &stacks.DexStackProps{
		StackProps:      stackProps(),
		Core:            core,
		Vpc:             net.Vpc,
		Cluster:         platform.Cluster,
		HttpsListener:   edge.HttpsListener,
		AlbSecurityGrp:  edge.AlbSecurityGroup,
		Namespace:       platform.Namespace,
		ImageTag:        envOr("IMAGE_TAG", "latest"),
		AllowedEmailDom: envOr("ALLOWED_EMAIL_DOMAIN", "fufild.com"),
	})

	_ = stacks.NewControlPlaneStack(app, core.StackName("control-plane"), &stacks.ControlPlaneStackProps{
		StackProps:         stackProps(),
		Core:               core,
		Vpc:                net.Vpc,
		Cluster:            platform.Cluster,
		HttpsListener:      edge.HttpsListener,
		AlbSecurityGrp:     edge.AlbSecurityGroup,
		DbSecurityGroupId:  *data.DbSecurityGroup.SecurityGroupId(),
		DbSecretArn:        data.SecretArn,
		DbHost:             data.Host,
		DbPort:             data.Port,
		BuildProject:       *build.Project.ProjectName(),
		BuildLogGroup:      build.LogGroupName,
		ImageTag:           envOr("IMAGE_TAG", "latest"),
		GitHubOrg:          envOr("GITHUB_ORG", "fufild"),
		AllowedEmailDom:    envOr("ALLOWED_EMAIL_DOMAIN", "fufild.com"),
		DexIssuer:          dex.Issuer,
		DexClientID:        dex.ClientID,
		DexClientSecretArn: *dex.ClientSecret.SecretArn(),
		DexClientSecret:    dex.ClientSecret,
		DexGRPCEndpoint:    dex.GRPCEndpoint,
		DexSecurityGroupId: *dex.SecurityGroup.SecurityGroupId(),
		FlowLogGroup:       net.FlowLogGroup,
		DnsLogGroup:        net.DnsLogGroup,
		VpcCidr:            net.VpcCidr,
	})

	app.Synth(nil)
}
