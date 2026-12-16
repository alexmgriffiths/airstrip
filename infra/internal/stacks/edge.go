package stacks

import (
	"airstrip/infra/internal/config"
	iconst "airstrip/infra/internal/constructs"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscertificatemanager"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsec2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awselasticloadbalancingv2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awss3"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type EdgeStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
	Vpc  awsec2.IVpc
}

type EdgeStack struct {
	awscdk.Stack
	Alb              awselasticloadbalancingv2.ApplicationLoadBalancer
	HttpsListener    awselasticloadbalancingv2.ApplicationListener
	AlbSecurityGroup awsec2.SecurityGroup
}

// NewEdgeStack creates the single internet-facing ALB every app shares.
//
// The wildcard certificate comes from the cert stack (or CERT_ARN). Combined
// with a wildcard CNAME at your DNS provider, a new app hostname needs zero manual
// steps: the control plane just adds a host-header listener rule on the
// HTTPS listener published to SSM.
func NewEdgeStack(scope constructs.Construct, id string, props *EdgeStackProps) *EdgeStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)

	albSg := awsec2.NewSecurityGroup(stack, jsii.String("AlbSg"), &awsec2.SecurityGroupProps{
		Vpc:              props.Vpc,
		AllowAllOutbound: jsii.Bool(true),
		Description:      jsii.String("ALB security group"),
	})

	alb := awselasticloadbalancingv2.NewApplicationLoadBalancer(stack, jsii.String("Alb"), &awselasticloadbalancingv2.ApplicationLoadBalancerProps{
		Vpc:            props.Vpc,
		InternetFacing: jsii.Bool(true),
		SecurityGroup:  albSg,
		// Drop requests with malformed headers before they reach any app.
		DropInvalidHeaderFields: jsii.Bool(true),
		// Every app hostname resolves here; losing it takes every app down.
		DeletionProtection: jsii.Bool(true),
	})

	// Access logs are the only per-request record of who reached which app.
	// 90 days covers the usual "when did this start" question.
	accessLogBucket := awss3.NewBucket(stack, jsii.String("AlbAccessLogBucket"), &awss3.BucketProps{
		BucketName:        jsii.String(props.Core.AppName + "-" + props.Core.Stage + "-alb-access-logs"),
		RemovalPolicy:     awscdk.RemovalPolicy_RETAIN,
		LifecycleRules:    &[]*awss3.LifecycleRule{{Expiration: awscdk.Duration_Days(jsii.Number(90))}},
		BlockPublicAccess: awss3.BlockPublicAccess_BLOCK_ALL(),
		Encryption:        awss3.BucketEncryption_S3_MANAGED,
		EnforceSSL:        jsii.Bool(true),
	})
	alb.LogAccessLogs(accessLogBucket, jsii.String("alb"))

	alb.AddListener(jsii.String("HttpListener"), &awselasticloadbalancingv2.BaseApplicationListenerProps{
		Port: jsii.Number(80),
		Open: jsii.Bool(true),
		DefaultAction: awselasticloadbalancingv2.ListenerAction_Redirect(&awselasticloadbalancingv2.RedirectOptions{
			Protocol:  jsii.String("HTTPS"),
			Port:      jsii.String("443"),
			Permanent: jsii.Bool(true),
		}),
	})

	cert := awscertificatemanager.Certificate_FromCertificateArn(stack, jsii.String("WildcardCert"), jsii.String(props.Core.CertArn))

	httpsListener := alb.AddListener(jsii.String("HttpsListener"), &awselasticloadbalancingv2.BaseApplicationListenerProps{
		Port:         jsii.Number(443),
		Open:         jsii.Bool(true),
		Certificates: &[]awselasticloadbalancingv2.IListenerCertificate{cert},
		SslPolicy:    awselasticloadbalancingv2.SslPolicy_TLS13_RES,
		DefaultAction: awselasticloadbalancingv2.ListenerAction_FixedResponse(jsii.Number(404), &awselasticloadbalancingv2.FixedResponseOptions{
			ContentType: jsii.String("text/plain"),
			MessageBody: jsii.String("no such app"),
		}),
	})

	ssm := outputs.NewCoreSSM(props.Core)

	iconst.PutStringParam(stack, "SsmBaseDomain", iconst.StringParamProps{Name: ssm.BaseDomain(), Value: props.Core.BaseDomain})
	iconst.PutStringParam(stack, "SsmAlbHttpsListenerArn", iconst.StringParamProps{Name: ssm.AlbHttpsListenerArn(), Value: *httpsListener.ListenerArn()})
	iconst.PutStringParam(stack, "SsmAlbArn", iconst.StringParamProps{Name: ssm.AlbArn(), Value: *alb.LoadBalancerArn()})
	iconst.PutStringParam(stack, "SsmAlbDnsName", iconst.StringParamProps{Name: ssm.AlbDnsName(), Value: *alb.LoadBalancerDnsName()})
	iconst.PutStringParam(stack, "SsmAlbSgId", iconst.StringParamProps{Name: ssm.AlbSecurityGroupId(), Value: *albSg.SecurityGroupId()})

	awscdk.NewCfnOutput(stack, jsii.String("AlbDnsName"), &awscdk.CfnOutputProps{
		Value:       alb.LoadBalancerDnsName(),
		Description: jsii.String("Point the wildcard CNAME *." + props.Core.BaseDomain + " at this (a plain DNS record, no proxy)"),
	})

	return &EdgeStack{Stack: stack, Alb: alb, HttpsListener: httpsListener, AlbSecurityGroup: albSg}
}
