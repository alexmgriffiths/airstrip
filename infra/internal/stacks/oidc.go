package stacks

import (
	"runway/infra/internal/config"
	iconst "runway/infra/internal/constructs"
	"runway/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type OidcStackProps struct {
	awscdk.StackProps
	Core         config.CoreConfig
	GitHubOrg    string
	GitHubRepo   string // the repo that holds this platform, e.g. "runway"
	GitHubBranch string
}

type OidcStack struct {
	awscdk.Stack
	Role awsiam.Role
}

// NewOidcStack lets this repository's GitHub Actions deploy the platform
// itself (core CDK stacks + the control plane image). Mirrors infra-core's
// oidc stack, including the immutable-subject workaround. An account can hold
// only one GitHub OIDC provider, which is fine: the sandbox account is new.
//
// This role is for the platform's own CI only. Apps deployed through Runway
// never get AWS credentials of any kind.
func NewOidcStack(scope constructs.Construct, id string, props *OidcStackProps) *OidcStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)

	provider := awsiam.NewOpenIdConnectProvider(stack, jsii.String("GitHubOidcProvider"), &awsiam.OpenIdConnectProviderProps{
		Url:       jsii.String("https://token.actions.githubusercontent.com"),
		ClientIds: &[]*string{jsii.String("sts.amazonaws.com")},
	})

	// Jobs that target a GitHub environment present the subject as
	// repo:{org}/{repo}:environment:{env}; plain jobs use ref:refs/heads/{b}.
	// The deploy workflow uses environment "sandbox", so both are trusted.
	suffixes := []string{":*"}
	if props.GitHubBranch != "" {
		suffixes = []string{":ref:refs/heads/" + props.GitHubBranch, ":environment:" + props.Core.Stage}
	}
	var subPatterns []string
	for _, suffix := range suffixes {
		subPatterns = append(subPatterns,
			"repo:"+props.GitHubOrg+"/"+props.GitHubRepo+suffix,
			"repo:"+props.GitHubOrg+"@*/"+props.GitHubRepo+"@*"+suffix,
		)
	}

	conditions := &map[string]interface{}{
		"StringEquals": map[string]interface{}{
			"token.actions.githubusercontent.com:aud": "sts.amazonaws.com",
		},
		"ForAnyValue:StringLike": map[string]interface{}{
			"token.actions.githubusercontent.com:sub": subPatterns,
		},
	}

	role := awsiam.NewRole(stack, jsii.String("GitHubActionsRole"), &awsiam.RoleProps{
		AssumedBy:          awsiam.NewOpenIdConnectPrincipal(provider, nil).WithConditions(conditions),
		RoleName:           jsii.String("GitHubActions-" + props.Core.AppName + "-" + props.Core.Stage),
		Description:        jsii.String("GitHub Actions OIDC role for deploying the " + props.Core.AppName + " platform"),
		MaxSessionDuration: awscdk.Duration_Hours(jsii.Number(1)),
	})

	// The platform's CI deploys every core stack, so it needs broad rights.
	// Same trade-off infra-core makes; acceptable in a dedicated account.
	role.AddManagedPolicy(awsiam.ManagedPolicy_FromAwsManagedPolicyName(jsii.String("AdministratorAccess")))

	ssm := outputs.NewCoreSSM(props.Core)
	iconst.PutStringParam(stack, "SsmGitHubActionsRoleArn", iconst.StringParamProps{Name: ssm.GitHubActionsRoleArn(), Value: *role.RoleArn()})

	awscdk.NewCfnOutput(stack, jsii.String("GitHubActionsRoleArn"), &awscdk.CfnOutputProps{Value: role.RoleArn()})

	return &OidcStack{Stack: stack, Role: role}
}
