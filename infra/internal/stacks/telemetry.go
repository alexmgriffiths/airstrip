package stacks

import (
	"fmt"

	"airstrip/infra/internal/config"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awselasticloadbalancingv2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awss3"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsservicediscovery"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsssm"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

// TelemetryStackProps wires the self-hosted telemetry backend into the
// shared network, cluster, load balancer and database.
type TelemetryStackProps struct {
	awscdk.StackProps
	Core           config.CoreConfig
	Vpc            awsec2.IVpc
	VpcCidr        string
	Cluster        awsecs.ICluster
	HttpsListener  awselasticloadbalancingv2.IApplicationListener
	AlbSecurityGrp awsec2.ISecurityGroup
	Namespace      awsservicediscovery.IPrivateDnsNamespace
	// DbSecurityGroupId is the platform Postgres's group; the task gets an
	// ingress rule on it for its metadata database.
	DbSecurityGroupId string
	// ImageTag pins the OpenObserve release (OPENOBSERVE_VERSION).
	ImageTag string
	// RetentionDays is how long traces, metrics and logs are kept.
	RetentionDays int
}

// TelemetryStack is OpenObserve, the platform's own traces, metrics and
// logs backend, run so that no task is a pet: one Fargate task whose data
// lives in S3 and whose metadata lives in the platform Postgres, so a
// replaced task loses at most the last minute of ingest. The control plane
// (and the browser, through the control plane) sends OTLP to it over the
// private network; people read it at telemetry.{baseDomain}.
type TelemetryStack struct {
	awscdk.Stack
	// Host is the in-VPC name the control plane exports to.
	Host string
	// Hostname is the public address people open.
	Hostname      string
	Service       awsecs.FargateService
	SecurityGroup awsec2.SecurityGroup
}

const (
	telemetryPort = 5080
	// telemetryRulePriority sits with the platform's own rules (control
	// plane 1, Dex 2); app rules are allocated from 100 up.
	telemetryRulePriority = 3
)

// TelemetryHost is the Cloud Map name of the backend inside the VPC.
func TelemetryHost(core config.CoreConfig) string {
	return "openobserve." + core.AppName + "-" + core.Stage + ".local"
}

// TelemetryHostname is the public address of the backend's UI.
func TelemetryHostname(core config.CoreConfig) string { return "telemetry." + core.BaseDomain }

// TelemetryOTLPEndpoint is the OTLP/HTTP base URL the control plane exports
// to: OpenObserve takes every signal under /api/{organization}, and the
// exporters append /v1/traces, /v1/metrics and /v1/logs themselves.
func TelemetryOTLPEndpoint(core config.CoreConfig) string {
	return fmt.Sprintf("http://%s:%d/api/default", TelemetryHost(core), telemetryPort)
}

// TelemetryRootEmail is the root login's name; the password is issued by
// the control plane at boot into SSM (outputs.TelemetryRootPassword).
func TelemetryRootEmail(core config.CoreConfig) string { return "telemetry@" + core.BaseDomain }

func NewTelemetryStack(scope constructs.Construct, id string, props *TelemetryStackProps) *TelemetryStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	core := props.Core
	ssm := outputs.NewCoreSSM(core)
	name := core.AppName + "-" + core.Stage
	hostname := TelemetryHostname(core)
	retention := props.RetentionDays
	if retention < 3 {
		retention = 30
	}

	// --- the data: every signal, as files in S3 ---------------------------
	// OpenObserve keeps the last minute or so in a local write-ahead log and
	// pushes closed files here; a compactor deletes what is older than the
	// retention. The lifecycle rule is the backstop for anything it missed.
	data := awss3.NewBucket(stack, jsii.String("Data"), &awss3.BucketProps{
		BucketName:        jsii.String(name + "-telemetry-" + *stack.Account()),
		BlockPublicAccess: awss3.BlockPublicAccess_BLOCK_ALL(),
		Encryption:        awss3.BucketEncryption_S3_MANAGED,
		EnforceSSL:        jsii.Bool(true),
		RemovalPolicy:     awscdk.RemovalPolicy_DESTROY,
		AutoDeleteObjects: jsii.Bool(true),
		LifecycleRules: &[]*awss3.LifecycleRule{{
			Expiration:                          awscdk.Duration_Days(jsii.Number(float64(retention + 15))),
			AbortIncompleteMultipartUploadAfter: awscdk.Duration_Days(jsii.Number(2)),
		}},
	})

	// --- what the control plane issues at boot -------------------------------
	// The root login's password and the metadata database's connection
	// string, placeholders from bootstrap-params.sh until the control plane
	// has booted once (this stack deploys after it).
	secureParam := func(id, pname string) awsssm.IStringParameter {
		return awsssm.StringParameter_FromSecureStringParameterAttributes(stack, jsii.String(id), &awsssm.SecureStringParameterAttributes{ParameterName: jsii.String(pname)})
	}
	rootPassword := secureParam("RootPassword", ssm.TelemetryRootPassword())
	metaDSN := secureParam("MetaDSN", ssm.TelemetryMetaDSN())

	logGroup := awslogs.NewLogGroup(stack, jsii.String("LogGroup"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/ecs/" + core.AppName + "/telemetry"),
		Retention:     awslogs.RetentionDays_TWO_WEEKS,
		RemovalPolicy: awscdk.RemovalPolicy_DESTROY,
	})

	execRole := awsiam.NewRole(stack, jsii.String("ExecutionRole"), &awsiam.RoleProps{
		AssumedBy: awsiam.NewServicePrincipal(jsii.String("ecs-tasks.amazonaws.com"), nil),
		ManagedPolicies: &[]awsiam.IManagedPolicy{
			awsiam.ManagedPolicy_FromAwsManagedPolicyName(jsii.String("service-role/AmazonECSTaskExecutionRolePolicy")),
		},
	})
	// The task may read and write its own bucket and nothing else; the S3
	// client picks the task role up from the container credentials.
	taskRole := awsiam.NewRole(stack, jsii.String("TaskRole"), &awsiam.RoleProps{
		AssumedBy: awsiam.NewServicePrincipal(jsii.String("ecs-tasks.amazonaws.com"), nil),
	})
	data.GrantReadWrite(taskRole, nil)

	taskDef := awsecs.NewFargateTaskDefinition(stack, jsii.String("TaskDef"), &awsecs.FargateTaskDefinitionProps{
		Cpu:            jsii.Number(1024),
		MemoryLimitMiB: jsii.Number(2048),
		ExecutionRole:  execRole,
		TaskRole:       taskRole,
		RuntimePlatform: &awsecs.RuntimePlatform{
			CpuArchitecture:       awsecs.CpuArchitecture_X86_64(),
			OperatingSystemFamily: awsecs.OperatingSystemFamily_LINUX(),
		},
	})
	container := taskDef.AddContainer(jsii.String("openobserve"), &awsecs.ContainerDefinitionOptions{
		ContainerName: jsii.String("openobserve"),
		// AWS's public registry carries the same tags as Docker Hub and has
		// no anonymous pull limit worth worrying about for one task.
		Image:   awsecs.ContainerImage_FromRegistry(jsii.String("public.ecr.aws/zinclabs/openobserve:"+props.ImageTag), nil),
		Logging: awsecs.LogDrivers_AwsLogs(&awsecs.AwsLogDriverProps{LogGroup: logGroup, StreamPrefix: jsii.String("openobserve")}),
		Environment: &map[string]*string{
			// Single node whose storage is S3, not the node's disk.
			"ZO_LOCAL_MODE":         jsii.String("true"),
			"ZO_LOCAL_MODE_STORAGE": jsii.String("s3"),
			"ZO_S3_PROVIDER":        jsii.String("aws"),
			"ZO_S3_BUCKET_NAME":     data.BucketName(),
			"ZO_S3_REGION_NAME":     jsii.String(*stack.Region()),
			// Metadata (streams, users, dashboards, alerts) in the platform
			// Postgres, so a replaced task remembers everything.
			"ZO_META_STORE": jsii.String("postgres"),
			"ZO_DATA_DIR":   jsii.String("/data/"),
			// Closed WAL files go to S3 every 30 s and a file is closed after
			// 60 s at most, so a lost task costs about a minute of data.
			"ZO_MAX_FILE_RETENTION_TIME":     jsii.String("60"),
			"ZO_FILE_PUSH_INTERVAL":          jsii.String("30"),
			"ZO_COMPACT_DATA_RETENTION_DAYS": jsii.String(fmt.Sprintf("%d", retention)),
			"ZO_ROOT_USER_EMAIL":             jsii.String(TelemetryRootEmail(core)),
			"ZO_HTTP_PORT":                   jsii.String(fmt.Sprintf("%d", telemetryPort)),
			"ZO_WEB_URL":                     jsii.String("https://" + hostname),
			// No usage reports to the vendor from inside the platform.
			"ZO_TELEMETRY":               jsii.String("false"),
			"ZO_USAGE_REPORTING_ENABLED": jsii.String("false"),
		},
		Secrets: &map[string]awsecs.Secret{
			"ZO_ROOT_USER_PASSWORD": awsecs.Secret_FromSsmParameter(rootPassword),
			"ZO_META_POSTGRES_DSN":  awsecs.Secret_FromSsmParameter(metaDSN),
		},
		HealthCheck: &awsecs.HealthCheck{
			Command:     jsii.Strings("CMD-SHELL", fmt.Sprintf("curl -sf http://127.0.0.1:%d/healthz || exit 1", telemetryPort)),
			Interval:    awscdk.Duration_Seconds(jsii.Number(30)),
			Timeout:     awscdk.Duration_Seconds(jsii.Number(5)),
			Retries:     jsii.Number(3),
			StartPeriod: awscdk.Duration_Seconds(jsii.Number(60)),
		},
	})
	container.AddPortMappings(&awsecs.PortMapping{ContainerPort: jsii.Number(telemetryPort), Protocol: awsecs.Protocol_TCP})

	// The control plane exports to it over the private network; the ingest
	// API wants the root login, so the VPC-wide rule (like the pooler's)
	// exposes nothing without the password. People come in through the
	// load balancer.
	sg := awsec2.NewSecurityGroup(stack, jsii.String("Sg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(true),
		Description:      jsii.String(core.AppName + " telemetry backend"),
	})
	sg.AddIngressRule(awsec2.Peer_Ipv4(jsii.String(props.VpcCidr)), awsec2.Port_Tcp(jsii.Number(telemetryPort)), jsii.String("OTLP from the VPC (the control plane)"), nil)
	sg.AddIngressRule(awsec2.Peer_SecurityGroupId(props.AlbSecurityGrp.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(telemetryPort)), jsii.String("http from ALB"), nil)
	dbSg := awsec2.SecurityGroup_FromSecurityGroupId(stack, jsii.String("DbSg"), jsii.String(props.DbSecurityGroupId), &awsec2.SecurityGroupImportOptions{Mutable: jsii.Bool(true)})
	dbSg.AddIngressRule(awsec2.Peer_SecurityGroupId(sg.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(5432)), jsii.String("from the telemetry backend"), nil)

	service := awsecs.NewFargateService(stack, jsii.String("Service"), &awsecs.FargateServiceProps{
		Cluster:        props.Cluster,
		ServiceName:    jsii.String(core.AppName + "-telemetry"),
		TaskDefinition: taskDef,
		DesiredCount:   jsii.Number(1),
		SecurityGroups: &[]awsec2.ISecurityGroup{sg},
		VpcSubnets:     &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_WITH_EGRESS},
		CircuitBreaker: &awsecs.DeploymentCircuitBreaker{Enable: jsii.Bool(true), Rollback: jsii.Bool(true)},
		// One writer at a time: the old task stops before the new one
		// starts, so two nodes never push the same stream's files.
		MinHealthyPercent:    jsii.Number(0),
		MaxHealthyPercent:    jsii.Number(100),
		EnableExecuteCommand: jsii.Bool(false),
		CloudMapOptions: &awsecs.CloudMapOptions{
			Name:              jsii.String("openobserve"),
			CloudMapNamespace: props.Namespace,
			DnsRecordType:     awsservicediscovery.DnsRecordType_A,
			DnsTtl:            awscdk.Duration_Seconds(jsii.Number(10)),
		},
	})

	tg := awselasticloadbalancingv2.NewApplicationTargetGroup(stack, jsii.String("Tg"), &awselasticloadbalancingv2.ApplicationTargetGroupProps{
		Vpc:        props.Vpc,
		Port:       jsii.Number(telemetryPort),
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
		Priority: jsii.Number(telemetryRulePriority),
		Conditions: &[]awselasticloadbalancingv2.ListenerCondition{
			awselasticloadbalancingv2.ListenerCondition_HostHeaders(jsii.Strings(hostname)),
		},
		Action: awselasticloadbalancingv2.ListenerAction_Forward(&[]awselasticloadbalancingv2.IApplicationTargetGroup{tg}, nil),
	})

	awscdk.NewCfnOutput(stack, jsii.String("Url"), &awscdk.CfnOutputProps{
		Value:       jsii.String("https://" + hostname),
		Description: jsii.String("The telemetry backend; sign in as " + TelemetryRootEmail(core) + " with the password in SSM " + ssm.TelemetryRootPassword()),
	})

	return &TelemetryStack{Stack: stack, Host: TelemetryHost(core), Hostname: hostname, Service: service, SecurityGroup: sg}
}
