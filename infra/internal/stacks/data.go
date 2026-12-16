package stacks

import (
	"fmt"

	"airstrip/infra/internal/config"
	iconst "airstrip/infra/internal/constructs"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsrds"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type DataStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
	Vpc  awsec2.IVpc
}

type DataStack struct {
	awscdk.Stack
	DbSecurityGroup awsec2.SecurityGroup
	SecretArn       string
	Host            string
	Port            string
}

// NewDataStack creates the one shared Postgres instance.
//
// The control plane owns the "{platform}" database on it. Every app that asks for
// a database gets its own DATABASE and its own ROLE on this instance,
// provisioned by the control plane at request time, and the resulting URL is
// written to /{platform}/{stage}/apps/{app}/DATABASE_URL as a SecureString.
// Nothing here is reachable from outside the VPC.
//
// There is deliberately no Redis: if an app ever needs one the control plane
// can add a sidecar container, since sandbox data has no persistence needs.
func NewDataStack(scope constructs.Construct, id string, props *DataStackProps) *DataStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	stage := props.Core.Stage

	dbSg := awsec2.NewSecurityGroup(stack, jsii.String("DatabaseSg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(false),
		Description:      jsii.String("Shared Postgres security group"),
	})

	// Ingress is granted per-consumer (control plane, app tasks, bastion) by
	// their own stacks referencing this SG id from SSM. No VPC-wide rule.

	subnetGroup := awsrds.NewSubnetGroup(stack, jsii.String("DbSubnetGroup"), &awsrds.SubnetGroupProps{
		Description: jsii.String("Subnet group for shared Postgres"),
		Vpc:         props.Vpc,
		VpcSubnets:  &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_ISOLATED},
	})

	engine := awsrds.DatabaseInstanceEngine_Postgres(&awsrds.PostgresInstanceEngineProps{
		Version: awsrds.PostgresEngineVersion_VER_16(),
	})

	// Every client already asks for TLS (the control plane, the app URLs and
	// the bastion all use sslmode=require); this makes the server refuse
	// anything else, so a misconfigured client fails instead of going plain.
	params := awsrds.NewParameterGroup(stack, jsii.String("DbParams"), &awsrds.ParameterGroupProps{
		Engine:      engine,
		Description: jsii.String("Shared Postgres: TLS required"),
		Parameters: &map[string]*string{
			"rds.force_ssl": jsii.String("1"),
		},
	})

	instance := awsrds.NewDatabaseInstance(stack, jsii.String("Database"), &awsrds.DatabaseInstanceProps{
		Engine:              engine,
		ParameterGroup:      params,
		InstanceType:        awsec2.InstanceType_Of(awsec2.InstanceClass_T4G, awsec2.InstanceSize_MICRO),
		Vpc:                 props.Vpc,
		VpcSubnets:          &awsec2.SubnetSelection{SubnetType: awsec2.SubnetType_PRIVATE_ISOLATED},
		SecurityGroups:      &[]awsec2.ISecurityGroup{dbSg},
		SubnetGroup:         subnetGroup,
		AllocatedStorage:    jsii.Number(20),
		MaxAllocatedStorage: jsii.Number(100),
		DatabaseName:        jsii.String(props.Core.AppName),
		Credentials: awsrds.Credentials_FromGeneratedSecret(jsii.String(props.Core.AppName+"_admin"), &awsrds.CredentialsBaseOptions{
			SecretName: jsii.String(fmt.Sprintf("/%s/%s/db-credentials", props.Core.AppName, stage)),
		}),
		// Production-readiness (2026-09-02): this one instance holds every
		// app's data. Multi-AZ gives a synchronous standby and automatic
		// failover (~+$15/mo on t4g.micro); the final snapshot on delete and
		// deletion protection were already in place. Backups cover two weeks
		// of point-in-time recovery. Postgres logs go to CloudWatch so failed
		// logins and slow statements are visible without a bastion session.
		BackupRetention:           awscdk.Duration_Days(jsii.Number(14)),
		CopyTagsToSnapshot:        jsii.Bool(true),
		DeletionProtection:        jsii.Bool(true),
		RemovalPolicy:             awscdk.RemovalPolicy_SNAPSHOT,
		StorageEncrypted:          jsii.Bool(true),
		MultiAz:                   jsii.Bool(true),
		CloudwatchLogsExports:     jsii.Strings("postgresql"),
		CloudwatchLogsRetention:   awslogs.RetentionDays_ONE_MONTH,
		AutoMinorVersionUpgrade:   jsii.Bool(true),
		EnablePerformanceInsights: jsii.Bool(false), // not offered on t4g.micro
	})

	ssm := outputs.NewCoreSSM(props.Core)

	iconst.PutStringParam(stack, "SsmDbHost", iconst.StringParamProps{Name: ssm.DatabaseHost(), Value: *instance.DbInstanceEndpointAddress()})
	iconst.PutStringParam(stack, "SsmDbPort", iconst.StringParamProps{Name: ssm.DatabasePort(), Value: *instance.DbInstanceEndpointPort()})
	iconst.PutStringParam(stack, "SsmDbName", iconst.StringParamProps{Name: ssm.DatabaseName(), Value: props.Core.AppName})
	iconst.PutStringParam(stack, "SsmDbSgId", iconst.StringParamProps{Name: ssm.DatabaseSecurityGroupId(), Value: *dbSg.SecurityGroupId()})
	iconst.PutStringParam(stack, "SsmDbSecretArn", iconst.StringParamProps{Name: ssm.DatabaseSecretArn(), Value: *instance.Secret().SecretArn()})

	awscdk.NewCfnOutput(stack, jsii.String("DatabaseEndpoint"), &awscdk.CfnOutputProps{
		Value:       instance.DbInstanceEndpointAddress(),
		Description: jsii.String("Shared Postgres endpoint"),
	})

	return &DataStack{
		Stack:           stack,
		DbSecurityGroup: dbSg,
		SecretArn:       *instance.Secret().SecretArn(),
		Host:            *instance.DbInstanceEndpointAddress(),
		Port:            *instance.DbInstanceEndpointPort(),
	}
}
