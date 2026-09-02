package stacks

import (
	"fmt"

	"runway/infra/internal/config"
	iconst "runway/infra/internal/constructs"
	"runway/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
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
// The control plane owns the "runway" database on it. Every app that asks for
// a database gets its own DATABASE and its own ROLE on this instance,
// provisioned by the control plane at request time, and the resulting URL is
// written to /runway/{stage}/apps/{app}/DATABASE_URL as a SecureString.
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

	instance := awsrds.NewDatabaseInstance(stack, jsii.String("Database"), &awsrds.DatabaseInstanceProps{
		Engine: awsrds.DatabaseInstanceEngine_Postgres(&awsrds.PostgresInstanceEngineProps{
			Version: awsrds.PostgresEngineVersion_VER_16(),
		}),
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
		BackupRetention:    awscdk.Duration_Days(jsii.Number(7)),
		DeletionProtection: jsii.Bool(true),
		RemovalPolicy:      awscdk.RemovalPolicy_SNAPSHOT,
		StorageEncrypted:   jsii.Bool(true),
		MultiAz:            jsii.Bool(false),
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
