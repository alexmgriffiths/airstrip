package config

import (
	"fmt"
	"os"
	"regexp"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/jsii-runtime-go"
)

// DefaultPlatformName is the slug the platform goes by when PLATFORM_NAME is
// unset. The slug names everything: stack prefixes, the SSM root
// (/{platform}/{stage}/...), the ECS cluster, the Cloud Map namespace, ECR
// repositories, IAM roles and the S3 bucket prefixes. Besides the Go module
// path, PLATFORM_NAME and PRODUCT_NAME are the only places the name lives.
const DefaultPlatformName = "airstrip"

// DefaultProductName is the display name (PRODUCT_NAME) shown to people:
// Slack cards, the GitHub App description, error messages.
const DefaultProductName = "Airstrip"

// platformNameRe keeps the slug usable everywhere it lands: a DNS label, an
// ECR repository path, an SSM path segment, a Postgres identifier and, upper
// cased, an environment variable prefix.
var platformNameRe = regexp.MustCompile(`^[a-z][a-z0-9]{1,15}$`)

// DefaultStage names one deployment of the platform (STAGE). Apps do not get
// uat/prod environments; a deployment is one stage.
const DefaultStage = "sandbox"

// DefaultBaseDomain is the parent of every app hostname
// ({slug}.{BaseDomain}). The cert stack requests a wildcard certificate for
// it; CERT_ARN can point at an existing one instead. Set BASE_DOMAIN to a
// domain you own; the default is a placeholder.
const DefaultBaseDomain = "platform.test"

type CoreConfig struct {
	// AppName is the platform slug (PLATFORM_NAME); every resource name
	// derives from it.
	AppName string
	// ProductName is the display name (PRODUCT_NAME).
	ProductName string
	Stage       string
	Env         *awscdk.Environment
	BaseDomain  string
	CertArn     string
}

// ParsePlatformName validates a platform slug.
func ParsePlatformName(v string) (string, error) {
	if !platformNameRe.MatchString(v) {
		return "", fmt.Errorf("PLATFORM_NAME %q must match %s (lower-case letters and digits, 2-16 characters, starting with a letter)", v, platformNameRe)
	}
	return v, nil
}

// PlatformNameFromEnv reads PLATFORM_NAME (default DefaultPlatformName) and
// fails fast on a value that could not name a stack, a repository or an
// environment variable.
func PlatformNameFromEnv() string {
	v := os.Getenv("PLATFORM_NAME")
	if v == "" {
		v = DefaultPlatformName
	}
	name, err := ParsePlatformName(v)
	if err != nil {
		panic(err)
	}
	return name
}

// ProductNameFromEnv reads PRODUCT_NAME (default DefaultProductName).
func ProductNameFromEnv() string {
	if v := os.Getenv("PRODUCT_NAME"); v != "" {
		return v
	}
	return DefaultProductName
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
