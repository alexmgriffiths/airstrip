package stacks

import (
	"airstrip/infra/internal/config"
	iconst "airstrip/infra/internal/constructs"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscertificatemanager"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type CertStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
}

type CertStack struct {
	awscdk.Stack
	CertificateArn string
}

// NewCertStack requests the one wildcard certificate the whole platform uses:
// {BaseDomain} plus *.{BaseDomain}. ACM public certificates cost nothing.
//
// Validation is by DNS, and the record lives at your DNS provider, so the first
// deploy pauses at this stack until the validation CNAME exists. Get it with:
//
//	aws acm describe-certificate --certificate-arn <arn> \
//	  --query 'Certificate.DomainValidationOptions[0].ResourceRecord'
//
// A wildcard and its apex share one validation record, so it is one CNAME,
// once. ACM renews the certificate automatically as long as it stays in place.
//
// The certificate is its own stack so that recreating the ALB never
// re-issues it and the RETAIN policy keeps it if the stack is ever deleted.
func NewCertStack(scope constructs.Construct, id string, props *CertStackProps) *CertStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)

	cert := awscertificatemanager.NewCertificate(stack, jsii.String("Wildcard"), &awscertificatemanager.CertificateProps{
		DomainName:              jsii.String(props.Core.BaseDomain),
		SubjectAlternativeNames: jsii.Strings("*." + props.Core.BaseDomain),
		Validation:              awscertificatemanager.CertificateValidation_FromDns(nil),
	})
	cert.ApplyRemovalPolicy(awscdk.RemovalPolicy_RETAIN)

	ssm := outputs.NewCoreSSM(props.Core)
	iconst.PutStringParam(stack, "SsmCertArn", iconst.StringParamProps{Name: ssm.AlbCertArn(), Value: *cert.CertificateArn()})

	awscdk.NewCfnOutput(stack, jsii.String("CertificateArn"), &awscdk.CfnOutputProps{
		Value:       cert.CertificateArn(),
		Description: jsii.String("Wildcard certificate for " + props.Core.BaseDomain + "; add the validation CNAME at your DNS provider (a plain DNS record, no proxy)"),
	})

	return &CertStack{Stack: stack, CertificateArn: *cert.CertificateArn()}
}
