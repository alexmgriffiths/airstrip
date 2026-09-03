package stacks

import (
	"runway/infra/internal/config"
	iconst "runway/infra/internal/constructs"
	"runway/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecr"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awselasticloadbalancingv2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssecretsmanager"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsssm"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type ControlPlaneStackProps struct {
	awscdk.StackProps
	Core               config.CoreConfig
	Vpc                awsec2.IVpc
	Cluster            awsecs.ICluster
	HttpsListener      awselasticloadbalancingv2.ApplicationListener
	AlbSecurityGrp     awsec2.ISecurityGroup
	DbSecurityGroupId  string
	DbSecretArn        string
	DbHost             string
	DbPort             string
	BuildProject       string
	BuildLogGroup      string
	ImageTag           string
	GitHubOrg          string
	AllowedEmailDom    string
	DexIssuer          string
	DexClientID        string
	DexClientSecretArn string
	DexClientSecret    awssecretsmanager.ISecret
	DexGRPCEndpoint    string
	// DexSecurityGroupId is the broker task's SG; this stack adds the one
	// gRPC ingress rule (from the control plane task) to it.
	DexSecurityGroupId string
	// Egress evidence (network stack): the control plane runs Logs Insights
	// queries over these for the per-app Egress tab.
	FlowLogGroup string
	DnsLogGroup  string
	VpcCidr      string
}

const dexGRPCPortForControlPlane = 5557

type ControlPlaneStack struct {
	awscdk.Stack
	Service awsecs.FargateService
}

// controlPlaneSecrets are read from SSM SecureString parameters under
// /runway/{stage}/control-plane/. scripts/bootstrap-params.sh creates them
// as placeholders; an admin fills them in. ECS injects them at task start.
var controlPlaneSecrets = []string{
	"GITHUB_APP_ID",
	"GITHUB_APP_PRIVATE_KEY",
	"GITHUB_WEBHOOK_SECRET",
	"GOOGLE_CLIENT_ID",
	"GOOGLE_CLIENT_SECRET",
	"SESSION_SECRET",
}

// NewControlPlaneStack deploys the Runway control plane as the first tenant of
// the platform, at runway.{BaseDomain}, listener rule priority 1.
//
// It is the only workload in the account with meaningful AWS permissions, so
// those permissions are enumerated below rather than wildcarded, and the
// CloudFormation work for per-app stacks runs under a separate service role
// (AppStackRole) that the control plane can only pass, not assume.
func NewControlPlaneStack(scope constructs.Construct, id string, props *ControlPlaneStackProps) *ControlPlaneStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	core := props.Core
	ssm := outputs.NewCoreSSM(core)
	hostname := core.AppName + "." + core.BaseDomain

	// --- image -------------------------------------------------------------
	// Created by the build stack so an image can exist before this service.
	repo := awsecr.Repository_FromRepositoryName(stack, jsii.String("Repo"), jsii.String(core.AppName+"/control-plane"))

	logGroup := awslogs.NewLogGroup(stack, jsii.String("Logs"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/ecs/" + core.AppName + "/control-plane"),
		Retention:     awslogs.RetentionDays_ONE_MONTH,
		RemovalPolicy: awscdk.RemovalPolicy_DESTROY,
	})

	// --- CloudFormation service role for per-app stacks ---------------------
	// Sign-in gating is done by the ALB's authenticate-oidc action against the
	// self-hosted Dex broker (see the dex stack); the control plane keeps Dex's
	// one OAuth client in sync over gRPC.
	appStackRole := newAppStackRole(stack, core)
	if props.DexClientSecretArn != "" {
		appStackRole.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("secretsmanager:GetSecretValue"),
			Resources: jsii.Strings(props.DexClientSecretArn),
		}))
	}

	// --- execution role (pull image, write logs, read own secrets) -----------
	execRole := awsiam.NewRole(stack, jsii.String("ExecutionRole"), &awsiam.RoleProps{
		AssumedBy: awsiam.NewServicePrincipal(jsii.String("ecs-tasks.amazonaws.com"), nil),
		ManagedPolicies: &[]awsiam.IManagedPolicy{
			awsiam.ManagedPolicy_FromAwsManagedPolicyName(jsii.String("service-role/AmazonECSTaskExecutionRolePolicy")),
		},
	})
	execRole.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Actions:   jsii.Strings("ssm:GetParameters"),
		Resources: jsii.Strings(paramArn(stack, ssm.ControlPlaneParamPrefix()+"/*")),
	}))

	// --- task role (what the running control plane may do) ------------------
	taskRole := awsiam.NewRole(stack, jsii.String("TaskRole"), &awsiam.RoleProps{
		AssumedBy:   awsiam.NewServicePrincipal(jsii.String("ecs-tasks.amazonaws.com"), nil),
		Description: jsii.String(core.AppName + " control plane"),
	})
	attachControlPlanePolicies(stack, taskRole, appStackRole, core, props)

	// --- task definition -----------------------------------------------------
	taskDef := awsecs.NewFargateTaskDefinition(stack, jsii.String("TaskDef"), &awsecs.FargateTaskDefinitionProps{
		Cpu:            jsii.Number(512),
		MemoryLimitMiB: jsii.Number(1024),
		ExecutionRole:  execRole,
		TaskRole:       taskRole,
		RuntimePlatform: &awsecs.RuntimePlatform{
			CpuArchitecture:       awsecs.CpuArchitecture_X86_64(),
			OperatingSystemFamily: awsecs.OperatingSystemFamily_LINUX(),
		},
	})

	secrets := map[string]awsecs.Secret{}
	for _, name := range controlPlaneSecrets {
		param := awsssm.StringParameter_FromSecureStringParameterAttributes(stack, jsii.String("Param"+name), &awsssm.SecureStringParameterAttributes{
			ParameterName: jsii.String(ssm.ControlPlaneParamPrefix() + "/" + name),
		})
		secrets[name] = awsecs.Secret_FromSsmParameter(param)
	}
	// The Dex OAuth client secret, so the control plane can create the client.
	if props.DexClientSecret != nil {
		secrets["DEX_CLIENT_SECRET"] = awsecs.Secret_FromSecretsManager(props.DexClientSecret, nil)
	}

	env := map[string]*string{
		"PORT":                  jsii.String("8080"),
		"STAGE":                 jsii.String(core.Stage),
		"PLATFORM_NAME":         jsii.String(core.AppName),
		"BASE_DOMAIN":           jsii.String(core.BaseDomain),
		"PUBLIC_URL":            jsii.String("https://" + hostname),
		"AWS_REGION":            jsii.String(*stack.Region()),
		"GITHUB_ORG":            jsii.String(props.GitHubOrg),
		"ALLOWED_EMAIL_DOMAIN":  jsii.String(props.AllowedEmailDom),
		"CODEBUILD_PROJECT":     jsii.String(props.BuildProject),
		"BUILD_LOG_GROUP":       jsii.String(props.BuildLogGroup),
		"ECR_REGISTRY":          jsii.String(*stack.Account() + ".dkr.ecr." + *stack.Region() + ".amazonaws.com"),
		"DB_SECRET_ARN":         jsii.String(props.DbSecretArn),
		"DB_HOST":               jsii.String(props.DbHost),
		"DB_PORT":               jsii.String(props.DbPort),
		"DB_NAME":               jsii.String(core.AppName),
		"ECS_CLUSTER":           jsii.String(*props.Cluster.ClusterName()),
		"VPC_ID":                jsii.String(*props.Vpc.VpcId()),
		"PRIVATE_SUBNET_IDS":    jsii.String(joinSubnetIds(props.Vpc.PrivateSubnets())),
		"ALB_LISTENER_ARN":      jsii.String(*props.HttpsListener.ListenerArn()),
		"ALB_SG_ID":             jsii.String(*props.AlbSecurityGrp.SecurityGroupId()),
		"DB_SG_ID":              jsii.String(props.DbSecurityGroupId),
		"APP_STACK_ROLE_ARN":    jsii.String(*appStackRole.RoleArn()),
		"SSM_APPS_ROOT":         jsii.String(ssm.AppsRoot()),
		"SSM_BUILD_TOKENS":      jsii.String(ssm.BuildTokenPrefix()),
		"STATIC_DIR":            jsii.String("/app/web"),
		"DEX_ISSUER":            jsii.String(props.DexIssuer),
		"DEX_CLIENT_ID":         jsii.String(props.DexClientID),
		"DEX_CLIENT_SECRET_ARN": jsii.String(props.DexClientSecretArn),
		"DEX_GRPC_ENDPOINT":     jsii.String(props.DexGRPCEndpoint),
		"FLOW_LOG_GROUP":        jsii.String(props.FlowLogGroup),
		"DNS_LOG_GROUP":         jsii.String(props.DnsLogGroup),
		"VPC_CIDR":              jsii.String(props.VpcCidr),
	}

	container := taskDef.AddContainer(jsii.String("api"), &awsecs.ContainerDefinitionOptions{
		ContainerName: jsii.String("api"),
		Image:         awsecs.ContainerImage_FromEcrRepository(repo, jsii.String(props.ImageTag)),
		Logging:       awsecs.LogDrivers_AwsLogs(&awsecs.AwsLogDriverProps{LogGroup: logGroup, StreamPrefix: jsii.String("api")}),
		Environment:   &env,
		Secrets:       &secrets,
		HealthCheck: &awsecs.HealthCheck{
			// Distroless image: no shell, no wget. The binary probes itself.
			Command:     jsii.Strings("CMD", "/app/api", "-healthcheck"),
			Interval:    awscdk.Duration_Seconds(jsii.Number(30)),
			Timeout:     awscdk.Duration_Seconds(jsii.Number(5)),
			Retries:     jsii.Number(3),
			StartPeriod: awscdk.Duration_Seconds(jsii.Number(30)),
		},
		ReadonlyRootFilesystem: jsii.Bool(true),
	})
	container.AddPortMappings(&awsecs.PortMapping{ContainerPort: jsii.Number(8080), Protocol: awsecs.Protocol_TCP})

	// --- network -------------------------------------------------------------
	sg := awsec2.NewSecurityGroup(stack, jsii.String("Sg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(true),
		Description:      jsii.String(core.AppName + " control plane"),
	})
	sg.AddIngressRule(awsec2.Peer_SecurityGroupId(props.AlbSecurityGrp.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(8080)), jsii.String("from ALB"), nil)

	// Postgres from the control plane only. The rule lives in THIS stack
	// (imported SG, mutable) so the data stack never depends on us. App
	// tasks get their own rule from their own per-app stack the same way.
	dbSg := awsec2.SecurityGroup_FromSecurityGroupId(stack, jsii.String("DbSg"), jsii.String(props.DbSecurityGroupId), &awsec2.SecurityGroupImportOptions{Mutable: jsii.Bool(true)})
	dbSg.AddIngressRule(awsec2.Peer_SecurityGroupId(sg.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(5432)), jsii.String("from control plane"), nil)

	// Dex gRPC (client management) from the control plane only, same pattern.
	// The API is plaintext and unauthenticated, so this rule is the whole
	// access control; app tasks in the same VPC must not match it.
	if props.DexSecurityGroupId != "" {
		dexSg := awsec2.SecurityGroup_FromSecurityGroupId(stack, jsii.String("DexSg"), jsii.String(props.DexSecurityGroupId), &awsec2.SecurityGroupImportOptions{Mutable: jsii.Bool(true)})
		dexSg.AddIngressRule(awsec2.Peer_SecurityGroupId(sg.SecurityGroupId(), nil), awsec2.Port_Tcp(jsii.Number(dexGRPCPortForControlPlane)), jsii.String("grpc from control plane"), nil)
	}

	service := awsecs.NewFargateService(stack, jsii.String("Service"), &awsecs.FargateServiceProps{
		Cluster:        props.Cluster,
		ServiceName:    jsii.String(core.AppName + "-control-plane"),
		TaskDefinition: taskDef,
		DesiredCount:   jsii.Number(1),
		SecurityGroups: &[]awsec2.ISecurityGroup{sg},
		VpcSubnets:     &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_WITH_EGRESS},
		CircuitBreaker: &awsecs.DeploymentCircuitBreaker{Enable: jsii.Bool(true), Rollback: jsii.Bool(true)},
		// Start the replacement before stopping the current task, so a roll
		// (every push to main) does not take the UI and the webhook down.
		MinHealthyPercent:      jsii.Number(100),
		MaxHealthyPercent:      jsii.Number(200),
		HealthCheckGracePeriod: awscdk.Duration_Seconds(jsii.Number(60)),
		EnableExecuteCommand:   jsii.Bool(false),
	})

	// --- ingress -------------------------------------------------------------
	tg := awselasticloadbalancingv2.NewApplicationTargetGroup(stack, jsii.String("Tg"), &awselasticloadbalancingv2.ApplicationTargetGroupProps{
		Vpc:        props.Vpc,
		Port:       jsii.Number(8080),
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
		Priority: jsii.Number(1),
		Conditions: &[]awselasticloadbalancingv2.ListenerCondition{
			awselasticloadbalancingv2.ListenerCondition_HostHeaders(jsii.Strings(hostname)),
		},
		Action: awselasticloadbalancingv2.ListenerAction_Forward(&[]awselasticloadbalancingv2.IApplicationTargetGroup{tg}, nil),
	})

	// --- outputs -------------------------------------------------------------
	iconst.PutStringParam(stack, "SsmServiceName", iconst.StringParamProps{Name: ssm.ControlPlaneServiceName(), Value: *service.ServiceName()})
	iconst.PutStringParam(stack, "SsmAppStackRoleArn", iconst.StringParamProps{Name: ssm.AppStackRoleArn(), Value: *appStackRole.RoleArn()})

	awscdk.NewCfnOutput(stack, jsii.String("Url"), &awscdk.CfnOutputProps{Value: jsii.String("https://" + hostname)})
	awscdk.NewCfnOutput(stack, jsii.String("GoogleRedirectUri"), &awscdk.CfnOutputProps{
		Value:       jsii.String("https://dex." + core.BaseDomain + "/callback"),
		Description: jsii.String("Add as the authorized redirect URI on the Google OAuth client (once)"),
	})

	return &ControlPlaneStack{Stack: stack, Service: service}
}

// newAppStackRole is the CloudFormation service role used to create, update
// and delete per-app stacks. It can only touch resources whose names carry
// the platform prefix, so a bug in the control plane cannot reach outside
// the app namespace.
func newAppStackRole(stack awscdk.Stack, core config.CoreConfig) awsiam.Role {
	ssm := outputs.NewCoreSSM(core)
	role := awsiam.NewRole(stack, jsii.String("AppStackRole"), &awsiam.RoleProps{
		AssumedBy:   awsiam.NewServicePrincipal(jsii.String("cloudformation.amazonaws.com"), nil),
		RoleName:    jsii.String(core.AppName + "-" + core.Stage + "-app-stack-role"),
		Description: jsii.String("CloudFormation service role for " + core.AppName + " per-app stacks"),
	})

	appRoleArn := *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("iam"),
		Region:       jsii.String(""),
		Resource:     jsii.String("role"),
		ResourceName: jsii.String(core.AppName + "-app-*"),
	})

	statements := []awsiam.PolicyStatement{
		// IAM roles for app tasks.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"iam:CreateRole", "iam:DeleteRole", "iam:GetRole", "iam:UpdateRole",
				"iam:UpdateRoleDescription", "iam:UpdateAssumeRolePolicy",
				"iam:PutRolePolicy", "iam:DeleteRolePolicy", "iam:GetRolePolicy",
				"iam:AttachRolePolicy", "iam:DetachRolePolicy",
				// The AWS::IAM::Role handler reads a role back after every
				// write (create, update, delete) with these; without them it
				// retries until its timeout and the stack hangs in progress.
				"iam:ListRolePolicies", "iam:ListAttachedRolePolicies", "iam:ListRoleTags",
				"iam:TagRole", "iam:UntagRole", "iam:PassRole",
			),
			Resources: jsii.Strings(appRoleArn),
		}),
		// ECS task definitions and services.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"ecs:RegisterTaskDefinition", "ecs:DeregisterTaskDefinition", "ecs:DescribeTaskDefinition",
				"ecs:CreateService", "ecs:UpdateService", "ecs:DeleteService", "ecs:DescribeServices",
				"ecs:TagResource", "ecs:UntagResource",
			),
			Resources: jsii.Strings("*"),
		}),
		// Load balancer target groups and rules.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"elasticloadbalancing:CreateTargetGroup", "elasticloadbalancing:DeleteTargetGroup",
				"elasticloadbalancing:ModifyTargetGroup", "elasticloadbalancing:ModifyTargetGroupAttributes",
				"elasticloadbalancing:DescribeTargetGroups", "elasticloadbalancing:DescribeTargetGroupAttributes",
				"elasticloadbalancing:CreateRule", "elasticloadbalancing:DeleteRule", "elasticloadbalancing:ModifyRule",
				"elasticloadbalancing:DescribeRules", "elasticloadbalancing:DescribeListeners",
				"elasticloadbalancing:AddTags", "elasticloadbalancing:RemoveTags", "elasticloadbalancing:DescribeTags",
			),
			Resources: jsii.Strings("*"),
		}),
		// Security groups.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"ec2:CreateSecurityGroup", "ec2:DeleteSecurityGroup", "ec2:DescribeSecurityGroups",
				"ec2:AuthorizeSecurityGroupIngress", "ec2:RevokeSecurityGroupIngress",
				"ec2:AuthorizeSecurityGroupEgress", "ec2:RevokeSecurityGroupEgress",
				"ec2:CreateTags", "ec2:DescribeVpcs", "ec2:DescribeSubnets",
			),
			Resources: jsii.Strings("*"),
		}),
		// Log groups under the app prefix.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"logs:CreateLogGroup", "logs:DeleteLogGroup", "logs:PutRetentionPolicy",
				"logs:DescribeLogGroups", "logs:TagLogGroup", "logs:TagResource", "logs:UntagResource",
			),
			Resources: jsii.Strings(
				*stack.FormatArn(&awscdk.ArnComponents{
					Service:      jsii.String("logs"),
					Resource:     jsii.String("log-group"),
					ResourceName: jsii.String("/ecs/" + core.AppName + "/*"),
					ArnFormat:    awscdk.ArnFormat_COLON_RESOURCE_NAME,
				}),
			),
		}),
		// DescribeLogGroups cannot be scoped to a group; CloudFormation's
		// pre-creation validation uses it to check the log group does not
		// already exist.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("logs:DescribeLogGroups"),
			Resources: jsii.Strings("*"),
		}),
		// Per-app S3 buckets.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"s3:CreateBucket", "s3:DeleteBucket", "s3:GetBucket*", "s3:ListBucket",
				"s3:PutBucketPublicAccessBlock", "s3:PutBucketOwnershipControls", "s3:PutEncryptionConfiguration",
				"s3:PutLifecycleConfiguration", "s3:PutBucketTagging", "s3:PutBucketVersioning", "s3:PutBucketPolicy", "s3:DeleteBucketPolicy",
				"s3:PutBucketCORS", "s3:DeleteBucketCors",
			),
			Resources: jsii.Strings("arn:aws:s3:::" + core.AppName + "-app-*"),
		}),
		// Read SSM under apps root (for validating the params exist).
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("ssm:GetParameters", "ssm:GetParameter"),
			Resources: jsii.Strings(paramArn(stack, ssm.AppsRoot()+"/*")),
		}),
		// Scheduled jobs: one EventBridge Scheduler schedule per job, named
		// after the app so the prefix bounds it. The schedule's own role is
		// a runway-app-* role covered by the IAM statement above.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"scheduler:CreateSchedule", "scheduler:UpdateSchedule", "scheduler:DeleteSchedule", "scheduler:GetSchedule",
				"scheduler:TagResource", "scheduler:UntagResource", "scheduler:ListTagsForResource",
			),
			Resources: jsii.Strings(
				*stack.FormatArn(&awscdk.ArnComponents{Service: jsii.String("scheduler"), Resource: jsii.String("schedule"), ResourceName: jsii.String("default/" + core.AppName + "-app-*"), ArnFormat: awscdk.ArnFormat_SLASH_RESOURCE_NAME}),
			),
		}),
	}
	for _, s := range statements {
		role.AddToPolicy(s)
	}
	return role
}

func attachControlPlanePolicies(stack awscdk.Stack, role awsiam.Role, appStackRole awsiam.Role, core config.CoreConfig, props *ControlPlaneStackProps) {
	ssm := outputs.NewCoreSSM(core)

	stackArn := *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("cloudformation"),
		Resource:     jsii.String("stack"),
		ResourceName: jsii.String(core.AppName + "-app-*/*"),
		ArnFormat:    awscdk.ArnFormat_SLASH_RESOURCE_NAME,
	})
	ecrArn := *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("ecr"),
		Resource:     jsii.String("repository"),
		ResourceName: jsii.String(core.AppName + "/*"),
		ArnFormat:    awscdk.ArnFormat_SLASH_RESOURCE_NAME,
	})
	buildArn := *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("codebuild"),
		Resource:     jsii.String("project"),
		ResourceName: jsii.String(props.BuildProject),
		ArnFormat:    awscdk.ArnFormat_SLASH_RESOURCE_NAME,
	})
	appLogsArn := *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("logs"),
		Resource:     jsii.String("log-group"),
		ResourceName: jsii.String("/ecs/" + core.AppName + "/*"),
		ArnFormat:    awscdk.ArnFormat_COLON_RESOURCE_NAME,
	})
	buildLogsArn := *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("logs"),
		Resource:     jsii.String("log-group"),
		ResourceName: jsii.String(props.BuildLogGroup + ":*"),
		ArnFormat:    awscdk.ArnFormat_COLON_RESOURCE_NAME,
	})

	statements := []awsiam.PolicyStatement{
		// Per-app CloudFormation stacks, under the dedicated service role.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"cloudformation:CreateStack", "cloudformation:UpdateStack", "cloudformation:DeleteStack",
				"cloudformation:DescribeStacks", "cloudformation:DescribeStackEvents", "cloudformation:DescribeStackResources",
				"cloudformation:GetTemplate", "cloudformation:CancelUpdateStack", "cloudformation:ContinueUpdateRollback",
			),
			Resources: jsii.Strings(stackArn),
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("cloudformation:ValidateTemplate", "cloudformation:ListStacks"),
			Resources: jsii.Strings("*"),
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("iam:PassRole"),
			Resources: jsii.Strings(*appStackRole.RoleArn()),
			Conditions: &map[string]interface{}{
				"StringEquals": map[string]interface{}{"iam:PassedToService": "cloudformation.amazonaws.com"},
			},
		}),
		// App image repositories.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"ecr:CreateRepository", "ecr:DeleteRepository", "ecr:DescribeRepositories",
				"ecr:DescribeImages", "ecr:ListImages", "ecr:BatchDeleteImage",
				"ecr:PutLifecyclePolicy", "ecr:PutImageScanningConfiguration", "ecr:TagResource",
			),
			Resources: jsii.Strings(ecrArn),
		}),
		// Builds.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("codebuild:StartBuild", "codebuild:StopBuild", "codebuild:BatchGetBuilds"),
			Resources: jsii.Strings(buildArn),
		}),
		// App secrets: full control under the apps root, nothing above it.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"ssm:PutParameter", "ssm:DeleteParameter", "ssm:DeleteParameters",
				"ssm:GetParameter", "ssm:GetParameters", "ssm:GetParametersByPath",
				"ssm:AddTagsToResource",
			),
			Resources: jsii.Strings(
				paramArn(stack, ssm.AppsRoot()+"/*"),
				paramArn(stack, ssm.BuildTokenPrefix()+"/*"),
			),
		}),
		// The one-click /setup/github flow stores the GitHub App credentials
		// under the control-plane prefix. Scoped to exactly those three names
		// so the task can write them once during setup but can never overwrite
		// its own session secret or the Google client secret, which are set out
		// of band and read-only to the running service.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings("ssm:PutParameter", "ssm:AddTagsToResource"),
			Resources: jsii.Strings(
				paramArn(stack, ssm.ControlPlaneParamPrefix()+"/GITHUB_APP_ID"),
				paramArn(stack, ssm.ControlPlaneParamPrefix()+"/GITHUB_WEBHOOK_SECRET"),
				paramArn(stack, ssm.ControlPlaneParamPrefix()+"/GITHUB_APP_PRIVATE_KEY"),
			),
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("ssm:DescribeParameters"),
			Resources: jsii.Strings("*"),
		}),
		// Logs for the UI.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("logs:FilterLogEvents", "logs:GetLogEvents", "logs:DescribeLogStreams"),
			Resources: jsii.Strings(appLogsArn, buildLogsArn),
		}),
		// Metrics tab: CloudWatch reads are not resource-scoped.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("cloudwatch:GetMetricData"),
			Resources: jsii.Strings("*"),
		}),
		// Egress tab: Logs Insights over the flow and DNS query logs only.
		// StartQuery is scoped to the group; fetching results is not.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings("logs:StartQuery"),
			Resources: jsii.Strings(
				*stack.FormatArn(&awscdk.ArnComponents{Service: jsii.String("logs"), Resource: jsii.String("log-group"), ResourceName: jsii.String(props.FlowLogGroup + ":*"), ArnFormat: awscdk.ArnFormat_COLON_RESOURCE_NAME}),
				*stack.FormatArn(&awscdk.ArnComponents{Service: jsii.String("logs"), Resource: jsii.String("log-group"), ResourceName: jsii.String(props.DnsLogGroup + ":*"), ArnFormat: awscdk.ArnFormat_COLON_RESOURCE_NAME}),
			),
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("logs:GetQueryResults", "logs:StopQuery"),
			Resources: jsii.Strings("*"),
		}),
		// ECS status for the UI and rollout tracking.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("ecs:DescribeServices", "ecs:DescribeTasks", "ecs:ListTasks", "ecs:DescribeTaskDefinition"),
			Resources: jsii.Strings("*"),
		}),
		// Scheduled jobs: "run now" starts one task from an app's own task
		// definition; the watcher stops one that outlives its limit. Only
		// app task definitions, only in this cluster, only app roles passed.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings("ecs:RunTask"),
			Resources: jsii.Strings(
				*stack.FormatArn(&awscdk.ArnComponents{Service: jsii.String("ecs"), Resource: jsii.String("task-definition"), ResourceName: jsii.String(core.AppName + "-app-*:*"), ArnFormat: awscdk.ArnFormat_SLASH_RESOURCE_NAME}),
			),
			Conditions: &map[string]interface{}{
				"ArnEquals": map[string]interface{}{"ecs:cluster": *props.Cluster.ClusterArn()},
			},
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings("ecs:StopTask"),
			Resources: jsii.Strings(
				*stack.FormatArn(&awscdk.ArnComponents{Service: jsii.String("ecs"), Resource: jsii.String("task"), ResourceName: jsii.String(*props.Cluster.ClusterName() + "/*"), ArnFormat: awscdk.ArnFormat_SLASH_RESOURCE_NAME}),
			),
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("ecs:TagResource"),
			Resources: jsii.Strings("*"),
			Conditions: &map[string]interface{}{
				"StringEquals": map[string]interface{}{"ecs:CreateAction": "RunTask"},
			},
		}),
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings("iam:PassRole"),
			Resources: jsii.Strings(
				*stack.FormatArn(&awscdk.ArnComponents{Service: jsii.String("iam"), Region: jsii.String(""), Resource: jsii.String("role"), ResourceName: jsii.String(core.AppName + "-app-*")}),
			),
			Conditions: &map[string]interface{}{
				"StringEquals": map[string]interface{}{"iam:PassedToService": "ecs-tasks.amazonaws.com"},
			},
		}),
		// Listener rules: read for priority allocation.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("elasticloadbalancing:DescribeRules", "elasticloadbalancing:DescribeListeners", "elasticloadbalancing:DescribeTargetHealth"),
			Resources: jsii.Strings("*"),
		}),
		// App buckets: empty and delete retained ones, and serve the Storage
		// tab (list, read, write, delete objects; presigned URLs are signed
		// with these same credentials, so they can never reach further).
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions: jsii.Strings(
				"s3:ListBucket", "s3:ListBucketVersions", "s3:GetBucketLocation", "s3:DeleteBucket",
				"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:DeleteObjectVersion", "s3:AbortMultipartUpload",
			),
			Resources: jsii.Strings("arn:aws:s3:::"+core.AppName+"-app-*", "arn:aws:s3:::"+core.AppName+"-app-*/*"),
		}),
		// The shared Postgres admin credentials, for provisioning app databases.
		awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
			Actions:   jsii.Strings("secretsmanager:GetSecretValue"),
			Resources: jsii.Strings(props.DbSecretArn),
		}),
	}
	for _, s := range statements {
		role.AddToPolicy(s)
	}
}

func paramArn(stack awscdk.Stack, name string) string {
	return *stack.FormatArn(&awscdk.ArnComponents{
		Service:      jsii.String("ssm"),
		Resource:     jsii.String("parameter"),
		ResourceName: jsii.String(trimLeadingSlash(name)),
		ArnFormat:    awscdk.ArnFormat_SLASH_RESOURCE_NAME,
	})
}

func joinSubnetIds(subnets *[]awsec2.ISubnet) string {
	out := ""
	for i, s := range *subnets {
		if i > 0 {
			out += ","
		}
		out += *s.SubnetId()
	}
	return out
}
