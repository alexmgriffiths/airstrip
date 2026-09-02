package config

import (
	"os"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/jsii-runtime-go"
)

// PlatformName is the single constant that names everything: stack prefixes,
// the SSM root (/runway/{stage}/...), the ECS cluster, the Cloud Map
// namespace, and the S3 bucket prefixes. Change it here and nowhere else.
const PlatformName = "runway"

// DefaultStage is the only stage the platform runs by default. Apps do not get
// uat/prod environments; the whole platform *is* the sandbox.
const DefaultStage = "sandbox"

// DefaultBaseDomain is the parent of every app hostname
// ({app}.sandbox.fufild.com). The cert stack requests a wildcard certificate
// for it; CERT_ARN can point at an existing one instead.
const DefaultBaseDomain = "sandbox.fufild.com"

type CoreConfig struct {
	AppName    string
	Stage      string
	Env        *awscdk.Environment
	BaseDomain string
	CertArn    string
}

func StageFromEnv() string {
	if v := os.Getenv("STAGE"); v != "" {
		return v
	}
	return DefaultStage
}

func BaseDomainFromEnv() string {
	if v := os.Getenv("BASE_DOMAIN"); v != "" {
		return v
	}
	return DefaultBaseDomain
}

// CertArnFromEnv optionally names an already-issued wildcard certificate for
// *.{BaseDomain}. When empty the cert stack requests one.
func CertArnFromEnv() string {
	return os.Getenv("CERT_ARN")
}

func CdkEnvFromEnv() *awscdk.Environment {
	account := os.Getenv("CDK_DEFAULT_ACCOUNT")
	region := os.Getenv("CDK_DEFAULT_REGION")

	return &awscdk.Environment{
		Account: jsii.String(account),
		Region:  jsii.String(region),
	}
}

func (c CoreConfig) StackName(suffix string) string {
	return c.AppName + "-" + c.Stage + "-" + suffix
}
