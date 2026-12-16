package stacks

import (
	"airstrip/infra/internal/config"
	iconst "airstrip/infra/internal/constructs"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsservicediscovery"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssns"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssqs"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type PlatformStackProps struct {
	awscdk.StackProps
	Core        config.CoreConfig
	Vpc         awsec2.IVpc
	UsageAlerts awssns.ITopic
}

type PlatformStack struct {
	awscdk.Stack
	JobUsageQueue awssqs.IQueue
	Cluster       awsecs.ICluster
	Namespace     awsservicediscovery.IPrivateDnsNamespace
}

func NewPlatformStack(scope constructs.Construct, id string, props *PlatformStackProps) *PlatformStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)

	// Cloud Map namespace owned by core.
	// Apps will register themselves into this namespace.
	namespaceName := props.Core.AppName + "-" + props.Core.Stage + ".local"

	ns := awsservicediscovery.NewPrivateDnsNamespace(stack, jsii.String("Namespace"), &awsservicediscovery.PrivateDnsNamespaceProps{
		Name: jsii.String(namespaceName),
		Vpc:  props.Vpc,
	})

	cluster := awsecs.NewCluster(stack, jsii.String("Cluster"), &awsecs.ClusterProps{
		Vpc:               props.Vpc,
		ClusterName:       jsii.String(props.Core.AppName + "-" + props.Core.Stage),
		ContainerInsights: jsii.Bool(true),
		// FARGATE + FARGATE_SPOT so per-app stacks can run on Spot.
		EnableFargateCapacityProviders: jsii.Bool(true),
	})

	usageQueue := newJobUsageQueue(stack, cluster.ClusterArn(), props.UsageAlerts)

	// Publish SSM outputs
	ssm := outputs.NewCoreSSM(props.Core)

	iconst.PutStringParam(stack, "SsmClusterArn", iconst.StringParamProps{
		Name:  ssm.ClusterArn(),
		Value: *cluster.ClusterArn(),
	})
	iconst.PutStringParam(stack, "SsmClusterName", iconst.StringParamProps{
		Name:  ssm.ClusterName(),
		Value: *cluster.ClusterName(),
	})

	iconst.PutStringParam(stack, "SsmSdNamespaceName", iconst.StringParamProps{
		Name:  ssm.ServiceDiscoveryNamespaceName(),
		Value: namespaceName,
	})
	iconst.PutStringParam(stack, "SsmSdNamespaceId", iconst.StringParamProps{
		Name:  ssm.ServiceDiscoveryNamespaceId(),
		Value: *ns.NamespaceId(),
	})

	return &PlatformStack{
		Stack:         stack,
		JobUsageQueue: usageQueue,
		Cluster:       cluster,
		Namespace:     ns,
	}
}
