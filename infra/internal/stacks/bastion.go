package stacks

import (
	"airstrip/infra/internal/config"
	iconst "airstrip/infra/internal/constructs"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type BastionStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
	Vpc  awsec2.IVpc
}

type BastionStack struct {
	awscdk.Stack
	BastionSg awsec2.SecurityGroup
}

func NewBastionStack(scope constructs.Construct, id string, props *BastionStackProps) *BastionStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	stage := props.Core.Stage
	appName := props.Core.AppName

	// Dedicated bastion security group.
	bastionSg := awsec2.NewSecurityGroup(stack, jsii.String("BastionSg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(true),
		Description:      jsii.String("Bastion host security group"),
	})

	// IAM role for SSM Session Manager
	role := awsiam.NewRole(stack, jsii.String("BastionRole"), &awsiam.RoleProps{
		AssumedBy: awsiam.NewServicePrincipal(jsii.String("ec2.amazonaws.com"), nil),
		ManagedPolicies: &[]awsiam.IManagedPolicy{
			awsiam.ManagedPolicy_FromAwsManagedPolicyName(jsii.String("AmazonSSMManagedInstanceCore")),
		},
	})

	// Allow reading SSM parameters for database connection strings and app configs.
	// Everything the platform owns lives under /{platform}/{stage}/ (including per-app params at
	// /{platform}/{stage}/apps/{app}/*), so a single prefix grant covers it all.
	role.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Effect: awsiam.Effect_ALLOW,
		Actions: &[]*string{
			jsii.String("ssm:GetParameter"),
			jsii.String("ssm:GetParameters"),
		},
		Resources: &[]*string{
			awscdk.Fn_Sub(
				jsii.String("arn:aws:ssm:${AWS::Region}:${AWS::AccountId}:parameter/"+appName+"/"+stage+"/*"),
				nil,
			),
		},
	}))

	// The control plane's own secrets (GitHub App private key, Google client
	// secret, session secret) are never needed from a shell. Deny them to the
	// instance outright so the prefix grant above cannot reach them.
	role.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Effect: awsiam.Effect_DENY,
		Actions: &[]*string{
			jsii.String("ssm:GetParameter"),
			jsii.String("ssm:GetParameters"),
			jsii.String("ssm:GetParametersByPath"),
		},
		Resources: &[]*string{
			awscdk.Fn_Sub(
				jsii.String("arn:aws:ssm:${AWS::Region}:${AWS::AccountId}:parameter/"+appName+"/"+stage+"/control-plane/*"),
				nil,
			),
		},
	}))

	// Allow reading the shared Postgres admin credentials from Secrets
	// Manager, and nothing else there (the Dex client secret lives under the
	// same prefix and has no business on a bastion).
	role.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Effect: awsiam.Effect_ALLOW,
		Actions: &[]*string{
			jsii.String("secretsmanager:GetSecretValue"),
		},
		Resources: &[]*string{
			awscdk.Fn_Sub(
				jsii.String("arn:aws:secretsmanager:${AWS::Region}:${AWS::AccountId}:secret:/"+appName+"/"+stage+"/db-credentials-*"),
				nil,
			),
		},
	}))

	// Amazon Linux 2023 ARM64
	machineImage := awsec2.MachineImage_LatestAmazonLinux2023(&awsec2.AmazonLinux2023ImageSsmParameterProps{
		CpuType: awsec2.AmazonLinuxCpuType_ARM_64,
	})

	// Install PostgreSQL client, network utilities, and SSH server for multiplexed tunneling
	userData := awsec2.UserData_ForLinux(nil)
	userData.AddCommands(
		jsii.String("yum update -y"),
		jsii.String("yum install -y postgresql15 telnet nc bind-utils openssh-server"),
		jsii.String("systemctl enable sshd"),
		jsii.String("systemctl start sshd"),
	)

	// Bastion in private subnets — SSM Session Manager works via NAT gateway
	instance := awsec2.NewInstance(stack, jsii.String("BastionInstance"), &awsec2.InstanceProps{
		Vpc:                   props.Vpc,
		InstanceType:          awsec2.InstanceType_Of(awsec2.InstanceClass_T4G, awsec2.InstanceSize_MICRO),
		MachineImage:          machineImage,
		SecurityGroup:         bastionSg,
		Role:                  role,
		VpcSubnets:            &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_WITH_EGRESS},
		UserData:              userData,
		SsmSessionPermissions: jsii.Bool(true),
	})

	awscdk.Tags_Of(instance).Add(jsii.String("Name"), jsii.String(appName+"-bastion-"+stage), nil)

	// Publish SSM outputs
	ssm := outputs.NewCoreSSM(props.Core)

	iconst.PutStringParam(stack, "SsmBastionInstanceId", iconst.StringParamProps{
		Name:  ssm.BastionInstanceId(),
		Value: *instance.InstanceId(),
	})
	iconst.PutStringParam(stack, "SsmBastionSgId", iconst.StringParamProps{
		Name:  ssm.BastionSecurityGroupId(),
		Value: *bastionSg.SecurityGroupId(),
	})

	// CfnOutputs
	awscdk.NewCfnOutput(stack, jsii.String("BastionInstanceId"), &awscdk.CfnOutputProps{
		Value:       instance.InstanceId(),
		Description: jsii.String("Bastion instance ID for SSM Session Manager"),
	})

	awscdk.NewCfnOutput(stack, jsii.String("SSMConnectCommand"), &awscdk.CfnOutputProps{
		Value: awscdk.Fn_Sub(
			jsii.String("aws ssm start-session --target ${InstanceId} --region ${AWS::Region}"),
			&map[string]*string{"InstanceId": instance.InstanceId()},
		),
		Description: jsii.String("Command to connect via SSM Session Manager"),
	})

	// IAM policy for developers — tunnels, ECS exec, logs, scoped to platform resources
	bastionAccessPolicy := awsiam.NewManagedPolicy(stack, jsii.String("BastionAccessPolicy"), &awsiam.ManagedPolicyProps{
		Description: jsii.String("Developer access policy for " + appName + " " + stage),
		Statements: &[]awsiam.PolicyStatement{

			// SSM: start interactive and port-forwarding sessions on the bastion
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ssm:StartSession"),
				},
				Resources: &[]*string{
					awscdk.Fn_Sub(
						jsii.String("arn:aws:ec2:${AWS::Region}:${AWS::AccountId}:instance/${InstanceId}"),
						&map[string]*string{"InstanceId": instance.InstanceId()},
					),
					jsii.String("arn:aws:ssm:*::document/AWS-StartPortForwardingSessionToRemoteHost"),
					jsii.String("arn:aws:ssm:*::document/AWS-StartSSHSession"),
					jsii.String("arn:aws:ssm:*::document/AWS-StartInteractiveCommand"),
					awscdk.Fn_Sub(
						jsii.String("arn:aws:ssm:${AWS::Region}:${AWS::AccountId}:document/SSM-SessionManagerRunShell"),
						nil,
					),
				},
			}),

			// SSM: send commands to bastion (tunnel helpers fetch config via bastion)
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ssm:SendCommand"),
				},
				Resources: &[]*string{
					awscdk.Fn_Sub(
						jsii.String("arn:aws:ec2:${AWS::Region}:${AWS::AccountId}:instance/${InstanceId}"),
						&map[string]*string{"InstanceId": instance.InstanceId()},
					),
					jsii.String("arn:aws:ssm:*::document/AWS-RunShellScript"),
				},
			}),

			// SSM: read command output
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ssm:GetCommandInvocation"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// SSM: read platform parameters
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ssm:GetParameter"),
					jsii.String("ssm:GetParametersByPath"),
				},
				Resources: &[]*string{
					awscdk.Fn_Sub(
						jsii.String("arn:aws:ssm:${AWS::Region}:${AWS::AccountId}:parameter/"+appName+"/"+stage+"/*"),
						nil,
					),
				},
			}),

			// SSM: never the control plane's own secrets, whatever else the
			// prefix grant above allows.
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_DENY,
				Actions: &[]*string{
					jsii.String("ssm:GetParameter"),
					jsii.String("ssm:GetParameters"),
					jsii.String("ssm:GetParametersByPath"),
				},
				Resources: &[]*string{
					awscdk.Fn_Sub(
						jsii.String("arn:aws:ssm:${AWS::Region}:${AWS::AccountId}:parameter/"+appName+"/"+stage+"/control-plane/*"),
						nil,
					),
				},
			}),

			// SSM: describe parameters (prefix discovery)
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ssm:DescribeParameters"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// SSM: describe/terminate sessions
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ssm:DescribeSessions"),
					jsii.String("ssm:GetConnectionStatus"),
					jsii.String("ssm:DescribeInstanceInformation"),
					jsii.String("ssm:DescribeInstanceProperties"),
					jsii.String("ssm:TerminateSession"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// ECS: status and exec into platform tasks
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ecs:ListServices"),
					jsii.String("ecs:DescribeServices"),
					jsii.String("ecs:ListTasks"),
					jsii.String("ecs:DescribeTasks"),
					jsii.String("ecs:ExecuteCommand"),
					jsii.String("ssmmessages:CreateControlChannel"),
					jsii.String("ssmmessages:CreateDataChannel"),
					jsii.String("ssmmessages:OpenControlChannel"),
					jsii.String("ssmmessages:OpenDataChannel"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// EC2: describe instances (for SSM)
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("ec2:DescribeInstances"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// CloudWatch Logs: enumerate groups/streams
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("logs:DescribeLogGroups"),
					jsii.String("logs:DescribeLogStreams"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// CloudWatch Metrics
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("cloudwatch:GetMetricData"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// ELB + RDS: describe for dashboards
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("elasticloadbalancing:DescribeLoadBalancers"),
					jsii.String("elasticloadbalancing:DescribeTargetGroups"),
					jsii.String("rds:DescribeDBInstances"),
				},
				Resources: &[]*string{
					jsii.String("*"),
				},
			}),

			// CloudWatch Logs: read/tail scoped to platform ECS log groups
			awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
				Effect: awsiam.Effect_ALLOW,
				Actions: &[]*string{
					jsii.String("logs:GetLogEvents"),
					jsii.String("logs:FilterLogEvents"),
					jsii.String("logs:StartLiveTail"),
				},
				Resources: &[]*string{
					awscdk.Fn_Sub(
						jsii.String("arn:aws:logs:${AWS::Region}:${AWS::AccountId}:log-group:/ecs/"+appName+"/*:*"),
						nil,
					),
				},
			}),
		},
	})

	// IAM group for bastion users
	bastionGroup := awsiam.NewGroup(stack, jsii.String("BastionUsersGroup"), &awsiam.GroupProps{
		GroupName:       jsii.String(appName + "-bastion-users-" + stage),
		ManagedPolicies: &[]awsiam.IManagedPolicy{bastionAccessPolicy},
	})

	awscdk.NewCfnOutput(stack, jsii.String("BastionAccessPolicyArn"), &awscdk.CfnOutputProps{
		Value:       bastionAccessPolicy.ManagedPolicyArn(),
		Description: jsii.String("IAM policy ARN for bastion SSM access"),
	})

	awscdk.NewCfnOutput(stack, jsii.String("BastionUsersGroupName"), &awscdk.CfnOutputProps{
		Value:       bastionGroup.GroupName(),
		Description: jsii.String("IAM group for bastion users — add team members here"),
	})

	return &BastionStack{Stack: stack, BastionSg: bastionSg}
}
