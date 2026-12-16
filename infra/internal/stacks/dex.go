package stacks

import (
	"airstrip/infra/internal/config"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecr"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awselasticloadbalancingv2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssecretsmanager"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsservicediscovery"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsssm"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

// DexStackProps wires the self-hosted Dex OIDC broker into the shared network,
// cluster, ALB and database.
type DexStackProps struct {
	awscdk.StackProps
	Core           config.CoreConfig
	Vpc            awsec2.IVpc
	Cluster        awsecs.ICluster
	HttpsListener  awselasticloadbalancingv2.IApplicationListener
	AlbSecurityGrp awsec2.ISecurityGroup
	Namespace      awsservicediscovery.IPrivateDnsNamespace
	ImageTag       string
	// AllowedEmailDom, when set, restricts app sign-in to one Google
	// Workspace domain (Dex hostedDomains). Empty means any Google account.
	AllowedEmailDom string
}

// DexStack is the Dex broker: one Fargate task at dex.{baseDomain} that
// federates to Google. Google registers exactly one redirect URI (Dex's
// /callback); the control plane keeps Dex's one OAuth client's redirect-URI
// list in sync with the app table over the gRPC API on the private network.
type DexStack struct {
	awscdk.Stack
	// ClientSecret holds the Dex OAuth client secret. The control plane reads
	// it to create the client; each gated app's stack resolves it into the
	// ALB authenticate-oidc action via a Secrets Manager dynamic reference.
	ClientSecret awssecretsmanager.ISecret
	Issuer       string // https://dex.{baseDomain}
	GRPCEndpoint string // dex.{baseDomain-internal}:5557 reached in-VPC
	ClientID     string
	Service      awsecs.FargateService
	// SecurityGroup is the broker task's SG. The control-plane stack grants
	// itself gRPC ingress on it; nothing else may.
	SecurityGroup awsec2.SecurityGroup
}

const (
	dexHTTPPort = 5556
	dexGRPCPort = 5557
)

// dexClientID is the one OAuth client every gated app shares; the control
// plane defaults DEX_CLIENT_ID to the same {platform}-apps.
func dexClientID(core config.CoreConfig) string { return core.AppName + "-apps" }

func NewDexStack(scope constructs.Construct, id string, props *DexStackProps) *DexStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	core := props.Core
	issuerHost := "dex." + core.BaseDomain
	issuer := "https://" + issuerHost

	// The OAuth client secret shared by the ALB and Dex. Generated once and
	// retained; never in a template.
	clientSecret := awssecretsmanager.NewSecret(stack, jsii.String("ClientSecret"), &awssecretsmanager.SecretProps{
		SecretName:    jsii.String("/" + core.AppName + "/" + core.Stage + "/dex/client-secret"),
		Description:   jsii.String("Dex OAuth client secret shared by the ALB and gated apps"),
		RemovalPolicy: awscdk.RemovalPolicy_RETAIN,
		GenerateSecretString: &awssecretsmanager.SecretStringGenerator{
			PasswordLength:     jsii.Number(48),
			ExcludePunctuation: jsii.Bool(true),
		},
	})

	// The Google OAuth client apps sign in through lives with this stack, not
	// the control plane: the control plane never sees it.
	ssm := outputs.NewCoreSSM(core)
	googleSecret := awsssm.StringParameter_FromSecureStringParameterAttributes(stack, jsii.String("GoogleSecret"),
		&awsssm.SecureStringParameterAttributes{ParameterName: jsii.String(ssm.DexParamPrefix() + "/GOOGLE_CLIENT_SECRET")})
	googleID := awsssm.StringParameter_FromSecureStringParameterAttributes(stack, jsii.String("GoogleId"),
		&awsssm.SecureStringParameterAttributes{ParameterName: jsii.String(ssm.DexParamPrefix() + "/GOOGLE_CLIENT_ID")})

	logGroup := awslogs.NewLogGroup(stack, jsii.String("LogGroup"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/ecs/" + core.AppName + "/dex"),
		Retention:     awslogs.RetentionDays_TWO_WEEKS,
		RemovalPolicy: awscdk.RemovalPolicy_DESTROY,
	})

	repo := awsecr.Repository_FromRepositoryName(stack, jsii.String("Repo"), jsii.String(core.AppName+"/dex"))

	execRole := awsiam.NewRole(stack, jsii.String("ExecutionRole"), &awsiam.RoleProps{
		AssumedBy: awsiam.NewServicePrincipal(jsii.String("ecs-tasks.amazonaws.com"), nil),
		ManagedPolicies: &[]awsiam.IManagedPolicy{
			awsiam.ManagedPolicy_FromAwsManagedPolicyName(jsii.String("service-role/AmazonECSTaskExecutionRolePolicy")),
		},
	})

	taskDef := awsecs.NewFargateTaskDefinition(stack, jsii.String("TaskDef"), &awsecs.FargateTaskDefinitionProps{
		Cpu:            jsii.Number(256),
		MemoryLimitMiB: jsii.Number(512),
		ExecutionRole:  execRole,
		RuntimePlatform: &awsecs.RuntimePlatform{
			CpuArchitecture:       awsecs.CpuArchitecture_X86_64(),
			OperatingSystemFamily: awsecs.OperatingSystemFamily_LINUX(),
		},
	})

	container := taskDef.AddContainer(jsii.String("dex"), &awsecs.ContainerDefinitionOptions{
		ContainerName: jsii.String("dex"),
		Image:         awsecs.ContainerImage_FromEcrRepository(repo, jsii.String(props.ImageTag)),
		Logging:       awsecs.LogDrivers_AwsLogs(&awsecs.AwsLogDriverProps{LogGroup: logGroup, StreamPrefix: jsii.String("dex")}),
		Environment: &map[string]*string{
			"DEX_ISSUER":          jsii.String(issuer),
			"DEX_CLIENT_ID":       jsii.String(dexClientID(core)),
			"DEX_HTTP_ADDR":       jsii.String("0.0.0.0:5556"),
			"DEX_GRPC_ADDR":       jsii.String("0.0.0.0:5557"),
			"DEX_GOOGLE_REDIRECT": jsii.String(issuer + "/callback"),
			"DEX_ALLOWED_DOMAIN":  jsii.String(props.AllowedEmailDom),
		},
		Secrets: &map[string]awsecs.Secret{
			"DEX_GOOGLE_ID":     awsecs.Secret_FromSsmParameter(googleID),
			"DEX_GOOGLE_SECRET": awsecs.Secret_FromSsmParameter(googleSecret),
			"DEX_CLIENT_SECRET": awsecs.Secret_FromSecretsManager(clientSecret, nil),
		},
	})
	container.AddPortMappings(
		&awsecs.PortMapping{ContainerPort: jsii.Number(dexHTTPPort), Protocol: awsecs.Protocol_TCP},
		&awsecs.PortMapping{ContainerPort: jsii.Number(dexGRPCPort), Protocol: awsecs.Protocol_TCP},
	)

	sg := awsec2.NewSecurityGroup(stack, jsii.String("Sg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(true),
		Description:      jsii.String(core.AppName + " dex broker"),
	})
	sg.AddIngressRule(awsec2.Peer_SecurityGroupId(props.AlbSecurityGrp.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(dexHTTPPort)), jsii.String("http from ALB"), nil)
	// The gRPC API (port 5557) is plaintext and unauthenticated: whoever can
	// reach it can rewrite the OAuth client every gated app signs in through.
	// So no rule for it lives here. The control-plane stack adds one ingress
	// rule from its own task security group to this SG (the same imported-SG
	// pattern the database uses). App tasks share the VPC but cannot reach it.

	service := awsecs.NewFargateService(stack, jsii.String("Service"), &awsecs.FargateServiceProps{
		Cluster:        props.Cluster,
		ServiceName:    jsii.String(core.AppName + "-dex"),
		TaskDefinition: taskDef,
		DesiredCount:   jsii.Number(1),
		SecurityGroups: &[]awsec2.ISecurityGroup{sg},
		VpcSubnets:     &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_WITH_EGRESS},
		CircuitBreaker: &awsecs.DeploymentCircuitBreaker{Enable: jsii.Bool(true), Rollback: jsii.Bool(true)},
		// Start the new task before stopping the old one: a Dex gap logs
		// every gated app's visitors out (in-memory signing keys).
		MinHealthyPercent:    jsii.Number(100),
		MaxHealthyPercent:    jsii.Number(200),
		EnableExecuteCommand: jsii.Bool(false),
		CloudMapOptions: &awsecs.CloudMapOptions{
			Name:              jsii.String("dex"),
			CloudMapNamespace: props.Namespace,
			DnsRecordType:     awsservicediscovery.DnsRecordType_A,
		},
	})

	tg := awselasticloadbalancingv2.NewApplicationTargetGroup(stack, jsii.String("Tg"), &awselasticloadbalancingv2.ApplicationTargetGroupProps{
		Vpc:        props.Vpc,
		Port:       jsii.Number(dexHTTPPort),
		Protocol:   awselasticloadbalancingv2.ApplicationProtocol_HTTP,
		TargetType: awselasticloadbalancingv2.TargetType_IP,
		Targets:    &[]awselasticloadbalancingv2.IApplicationLoadBalancerTarget{service},
		HealthCheck: &awselasticloadbalancingv2.HealthCheck{
			Path:     jsii.String("/healthz"),
			Interval: awscdk.Duration_Seconds(jsii.Number(30)),
		},
		DeregistrationDelay: awscdk.Duration_Seconds(jsii.Number(15)),
	})
	awselasticloadbalancingv2.NewApplicationListenerRule(stack, jsii.String("Rule"), &awselasticloadbalancingv2.ApplicationListenerRuleProps{
		Listener: props.HttpsListener,
		Priority: jsii.Number(2),
		Conditions: &[]awselasticloadbalancingv2.ListenerCondition{
			awselasticloadbalancingv2.ListenerCondition_HostHeaders(jsii.Strings(issuerHost)),
		},
		Action: awselasticloadbalancingv2.ListenerAction_Forward(&[]awselasticloadbalancingv2.IApplicationTargetGroup{tg}, nil),
	})

	return &DexStack{
		Stack:         stack,
		ClientSecret:  clientSecret,
		Issuer:        issuer,
		GRPCEndpoint:  "dex." + core.AppName + "-" + core.Stage + ".local:5557",
		ClientID:      dexClientID(core),
		Service:       service,
		SecurityGroup: sg,
	}
}
