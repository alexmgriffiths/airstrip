package stacks

import (
	"runway/infra/internal/config"
	iconst "runway/infra/internal/constructs"
	"runway/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsroute53resolver"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type NetworkStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
}

type NetworkStack struct {
	awscdk.Stack
	Vpc awsec2.IVpc
	// Egress evidence the control plane queries for the Egress tab.
	FlowLogGroup string
	DnsLogGroup  string
	VpcCidr      string
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

func NewNetworkStack(scope constructs.Construct, id string, props *NetworkStackProps) *NetworkStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)

	// 10.50.0.0/16 — must not overlap the platform core (10.30.0.0/16) or the earlier lisic sandbox (10.40.0.0/16) in case
	// this VPC ever needs peering back to it.
	vpc := awsec2.NewVpc(stack, jsii.String("Vpc"), &awsec2.VpcProps{
		MaxAzs:      jsii.Number(3),
		NatGateways: jsii.Number(1),
		IpAddresses: awsec2.IpAddresses_Cidr(jsii.String("10.50.0.0/16")),
		SubnetConfiguration: &[]*awsec2.SubnetConfiguration{
			{
				Name:       jsii.String("public"),
				SubnetType: awsec2.SubnetType_PUBLIC,
			},
			{
				Name:       jsii.String("private"),
				SubnetType: awsec2.SubnetType_PRIVATE_WITH_EGRESS,
			},
			{
				Name:       jsii.String("isolated"),
				SubnetType: awsec2.SubnetType_PRIVATE_ISOLATED,
			},
		},
	})

	// Only the free S3 gateway endpoint. Interface endpoints (ECR, Logs, SSM,
	// Secrets Manager, KMS) were measured at a few MB/day of traffic between
	// them; through the NAT that is cents, while the endpoints cost ~$7/AZ
	// each per month. Everything reaches AWS APIs via the NAT instead.
	vpc.AddGatewayEndpoint(jsii.String("S3Endpoint"), &awsec2.GatewayVpcEndpointOptions{
		Service: awsec2.GatewayVpcEndpointAwsService_S3(),
	})

	// Egress evidence. Two logs together answer "what did this app talk to":
	//
	//   - VPC flow logs (all traffic): every connection by source IP,
	//     destination IP, port and bytes. Attributable to a task by its IP.
	//   - Route 53 Resolver query logs: every DNS name a task looked up, and
	//     what it resolved to, again by source IP.
	//
	// Together they give hostnames and endpoints; what they cannot give is
	// the path inside an HTTPS request, which is encrypted end to end. The
	// control plane joins both against the task IPs it records per app and
	// shows the result on the app's Egress tab. GuardDuty reads the same
	// data through its own channel; these copies are ours, kept 90 days.
	flowLogs := awslogs.NewLogGroup(stack, jsii.String("FlowLogs"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/vpc/" + props.Core.AppName + "-" + props.Core.Stage + "/flow-logs"),
		Retention:     awslogs.RetentionDays_THREE_MONTHS,
		RemovalPolicy: awscdk.RemovalPolicy_RETAIN,
	})
	vpc.AddFlowLog(jsii.String("FlowLog"), &awsec2.FlowLogOptions{
		Destination: awsec2.FlowLogDestination_ToCloudWatchLogs(flowLogs, nil),
		TrafficType: awsec2.FlowLogTrafficType_ALL,
	})

	dnsLogs := awslogs.NewLogGroup(stack, jsii.String("DnsQueryLogs"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/vpc/" + props.Core.AppName + "-" + props.Core.Stage + "/dns-queries"),
		Retention:     awslogs.RetentionDays_THREE_MONTHS,
		RemovalPolicy: awscdk.RemovalPolicy_RETAIN,
	})
	queryLogging := awsroute53resolver.NewCfnResolverQueryLoggingConfig(stack, jsii.String("DnsQueryLogging"), &awsroute53resolver.CfnResolverQueryLoggingConfigProps{
		Name:           jsii.String(props.Core.AppName + "-" + props.Core.Stage),
		DestinationArn: dnsLogs.LogGroupArn(),
	})
	awsroute53resolver.NewCfnResolverQueryLoggingConfigAssociation(stack, jsii.String("DnsQueryLoggingVpc"), &awsroute53resolver.CfnResolverQueryLoggingConfigAssociationProps{
		ResolverQueryLogConfigId: queryLogging.AttrId(),
		ResourceId:               vpc.VpcId(),
	})

	ssm := outputs.NewCoreSSM(props.Core)

	privateSubnetIds := []string{}
	publicSubnetIds := []string{}
	isolatedSubnetIds := []string{}
	azs := []string{}

	for _, s := range *vpc.PrivateSubnets() {
		privateSubnetIds = append(privateSubnetIds, *s.SubnetId())
		if !contains(azs, *s.AvailabilityZone()) {
			azs = append(azs, *s.AvailabilityZone())
		}
	}
	for _, s := range *vpc.PublicSubnets() {
		publicSubnetIds = append(publicSubnetIds, *s.SubnetId())
		if !contains(azs, *s.AvailabilityZone()) {
			azs = append(azs, *s.AvailabilityZone())
		}
	}
	for _, s := range *vpc.IsolatedSubnets() {
		isolatedSubnetIds = append(isolatedSubnetIds, *s.SubnetId())
		if !contains(azs, *s.AvailabilityZone()) {
			azs = append(azs, *s.AvailabilityZone())
		}
	}

	iconst.PutStringParam(stack, "SsmVpcId", iconst.StringParamProps{
		Name:  ssm.VpcId(),
		Value: *vpc.VpcId(),
	})
	iconst.PutStringListParam(stack, "SsmPrivateSubnets", ssm.PrivateSubnetIds(), privateSubnetIds)
	iconst.PutStringListParam(stack, "SsmPublicSubnets", ssm.PublicSubnetIds(), publicSubnetIds)
	iconst.PutStringListParam(stack, "SsmIsolatedSubnets", ssm.IsolatedSubnetIds(), isolatedSubnetIds)
	iconst.PutStringListParam(stack, "SsmAvailabilityZones", ssm.AvailabilityZones(), azs)

	return &NetworkStack{
		Stack:        stack,
		Vpc:          vpc,
		FlowLogGroup: *flowLogs.LogGroupName(),
		DnsLogGroup:  *dnsLogs.LogGroupName(),
		VpcCidr:      *vpc.VpcCidrBlock(),
	}
}
