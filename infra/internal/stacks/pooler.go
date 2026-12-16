package stacks

import (
	"airstrip/infra/internal/config"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecr"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsservicediscovery"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsssm"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

// PoolerStackProps wires the connection pooler into the network, cluster and
// database.
type PoolerStackProps struct {
	awscdk.StackProps
	Core      config.CoreConfig
	Vpc       awsec2.IVpc
	VpcCidr   string
	Cluster   awsecs.ICluster
	Namespace awsservicediscovery.IPrivateDnsNamespace
	// DbSecurityGroupId is the database's SG; this stack adds the ingress
	// rule from the pooler tasks, the same imported-SG pattern the control
	// plane uses.
	DbSecurityGroupId string
	DbHost            string
	DbPort            string
	ImageTag          string
}

// PoolerStack is PgBouncer in front of the shared Postgres: two Fargate tasks
// at pooler.{platform}-{stage}.local:6432, one pool per app database in
// transaction mode, TLS on both sides. Every app's DATABASE_URL points here;
// the instance keeps a slice of its connections for direct access (the
// control plane, migrations). The pooler holds no app password: clients
// authenticate with SCRAM against verifiers the control plane keeps in a
// table, and PgBouncer passes the proof through to the server.
type PoolerStack struct {
	awscdk.Stack
	Host          string // pooler.{platform}-{stage}.local
	Port          int
	Service       awsecs.FargateService
	SecurityGroup awsec2.SecurityGroup
}

const poolerPort = 6432

func NewPoolerStack(scope constructs.Construct, id string, props *PoolerStackProps) *PoolerStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	core := props.Core
	ssm := outputs.NewCoreSSM(core)

	logGroup := awslogs.NewLogGroup(stack, jsii.String("LogGroup"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/ecs/" + core.AppName + "/pooler"),
		Retention:     awslogs.RetentionDays_TWO_WEEKS,
		RemovalPolicy: awscdk.RemovalPolicy_DESTROY,
	})
	repo := awsecr.Repository_FromRepositoryName(stack, jsii.String("Repo"), jsii.String(core.AppName+"/pooler"))

	// The pooler's own login (for auth_query and stats) and its TLS material.
	// The control plane writes these at boot; until then they are the
	// placeholders bootstrap-params.sh created, and the task exits on purpose.
	secureParam := func(id, name string) awsssm.IStringParameter {
		return awsssm.StringParameter_FromSecureStringParameterAttributes(stack, jsii.String(id), &awsssm.SecureStringParameterAttributes{ParameterName: jsii.String(name)})
	}
	authPassword := secureParam("AuthPassword", ssm.PoolerAuthPassword())
	tlsCert := secureParam("TlsCert", ssm.PoolerTLSCert())
	tlsKey := secureParam("TlsKey", ssm.PoolerTLSKey())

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
	container := taskDef.AddContainer(jsii.String("pgbouncer"), &awsecs.ContainerDefinitionOptions{
		ContainerName: jsii.String("pgbouncer"),
		Image:         awsecs.ContainerImage_FromEcrRepository(repo, jsii.String(props.ImageTag)),
		Logging:       awsecs.LogDrivers_AwsLogs(&awsecs.AwsLogDriverProps{LogGroup: logGroup, StreamPrefix: jsii.String("pgbouncer")}),
		Environment: &map[string]*string{
			"PGB_DB_HOST":         jsii.String(props.DbHost),
			"PGB_DB_PORT":         jsii.String(props.DbPort),
			"PGB_AUTH_USER":       jsii.String(core.AppName + "_pooler"),
			"PGB_POOL_SIZE":       jsii.String("3"),
			"PGB_RESERVE_POOL":    jsii.String("1"),
			"PGB_MAX_CLIENT_CONN": jsii.String("2000"),
		},
		Secrets: &map[string]awsecs.Secret{
			"PGB_AUTH_PASSWORD": awsecs.Secret_FromSsmParameter(authPassword),
			"PGB_TLS_CERT":      awsecs.Secret_FromSsmParameter(tlsCert),
			"PGB_TLS_KEY":       awsecs.Secret_FromSsmParameter(tlsKey),
		},
		HealthCheck: &awsecs.HealthCheck{
			Command:     jsii.Strings("CMD-SHELL", "nc -z 127.0.0.1 6432 || exit 1"),
			Interval:    awscdk.Duration_Seconds(jsii.Number(30)),
			Timeout:     awscdk.Duration_Seconds(jsii.Number(5)),
			Retries:     jsii.Number(3),
			StartPeriod: awscdk.Duration_Seconds(jsii.Number(15)),
		},
		ReadonlyRootFilesystem: jsii.Bool(false), // writes its rendered config and key under /tmp
	})
	container.AddPortMappings(&awsecs.PortMapping{ContainerPort: jsii.Number(poolerPort), Protocol: awsecs.Protocol_TCP})

	// App tasks live in per-app security groups created by their own stacks,
	// so the pooler admits the VPC on its port; SCRAM authentication and the
	// per-role limits are what keep one app out of another's database.
	sg := awsec2.NewSecurityGroup(stack, jsii.String("Sg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(true),
		Description:      jsii.String(core.AppName + " connection pooler"),
	})
	sg.AddIngressRule(awsec2.Peer_Ipv4(jsii.String(props.VpcCidr)), awsec2.Port_Tcp(jsii.Number(poolerPort)), jsii.String("postgres via the pooler, from the VPC"), nil)
	dbSg := awsec2.SecurityGroup_FromSecurityGroupId(stack, jsii.String("DbSg"), jsii.String(props.DbSecurityGroupId), &awsec2.SecurityGroupImportOptions{Mutable: jsii.Bool(true)})
	dbSg.AddIngressRule(awsec2.Peer_SecurityGroupId(sg.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(5432)), jsii.String("from the pooler"), nil)

	service := awsecs.NewFargateService(stack, jsii.String("Service"), &awsecs.FargateServiceProps{
		Cluster:        props.Cluster,
		ServiceName:    jsii.String(core.AppName + "-pooler"),
		TaskDefinition: taskDef,
		DesiredCount:   jsii.Number(2),
		SecurityGroups: &[]awsec2.ISecurityGroup{sg},
		VpcSubnets:     &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_WITH_EGRESS},
		CircuitBreaker: &awsecs.DeploymentCircuitBreaker{Enable: jsii.Bool(true), Rollback: jsii.Bool(true)},
		// Two tasks, rolled one at a time: a pooler gap is every database app
		// losing its connection at once.
		MinHealthyPercent:    jsii.Number(100),
		MaxHealthyPercent:    jsii.Number(200),
		EnableExecuteCommand: jsii.Bool(false),
		CloudMapOptions: &awsecs.CloudMapOptions{
			Name:              jsii.String("pooler"),
			CloudMapNamespace: props.Namespace,
			DnsRecordType:     awsservicediscovery.DnsRecordType_A,
			DnsTtl:            awscdk.Duration_Seconds(jsii.Number(10)),
		},
	})

	return &PoolerStack{
		Stack:         stack,
		Host:          "pooler." + core.AppName + "-" + core.Stage + ".local",
		Port:          poolerPort,
		Service:       service,
		SecurityGroup: sg,
	}
}
