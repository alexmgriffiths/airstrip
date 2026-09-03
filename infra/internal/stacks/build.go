package stacks

import (
	"os"
	"path/filepath"

	"runway/infra/internal/config"
	iconst "runway/infra/internal/constructs"
	"runway/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscodebuild"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsecr"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awss3"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
	"gopkg.in/yaml.v3"
)

type BuildStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
	// BuildspecPath points at builder/buildspec.yml in this repo. The file is
	// inlined into the CodeBuild project at synth time so the buildspec is
	// versioned here and deployed with CDK, not fetched from any repo at
	// build time.
	BuildspecPath string
}

type BuildStack struct {
	awscdk.Stack
	Project      awscodebuild.Project
	LogGroupName string
}

// NewBuildStack creates the single CodeBuild project every app build runs in.
//
// The project has no source of its own: the control plane starts each build
// with environment overrides (repo, commit, builder, image repo) and the
// buildspec clones the commit using a short-lived GitHub installation token
// it reads from SSM. Builds run outside the VPC so they can reach GitHub
// without going through the NAT. Builder and run images come from the ECR
// repo runway/mirror (kept fresh by .github/workflows/mirror.yml), never
// Docker Hub, whose anonymous pull limit CodeBuild's shared egress trips.
func NewBuildStack(scope constructs.Construct, id string, props *BuildStackProps) *BuildStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	ssm := outputs.NewCoreSSM(props.Core)

	spec := loadBuildspec(props.BuildspecPath)

	// The control plane's own image repository lives here, not in the
	// control-plane stack, so the image can be pushed before the service
	// that runs it exists. App repositories are created by the control plane
	// at app-creation time.
	repo := awsecr.NewRepository(stack, jsii.String("ControlPlaneRepo"), &awsecr.RepositoryProps{
		RepositoryName:  jsii.String(props.Core.AppName + "/control-plane"),
		ImageScanOnPush: jsii.Bool(true),
		RemovalPolicy:   awscdk.RemovalPolicy_RETAIN,
		LifecycleRules: &[]*awsecr.LifecycleRule{{
			Description:   jsii.String("keep last 20 images"),
			MaxImageCount: jsii.Number(20),
		}},
	})

	logGroup := awslogs.NewLogGroup(stack, jsii.String("BuildLogs"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/codebuild/" + props.Core.AppName + "-" + props.Core.Stage),
		Retention:     awslogs.RetentionDays_TWO_WEEKS,
		RemovalPolicy: awscdk.RemovalPolicy_DESTROY,
	})

	role := awsiam.NewRole(stack, jsii.String("BuildRole"), &awsiam.RoleProps{
		AssumedBy:   awsiam.NewServicePrincipal(jsii.String("codebuild.amazonaws.com"), nil),
		Description: jsii.String("CodeBuild role for " + props.Core.AppName + " app builds"),
	})

	// Push to any app repo. Repos are named {platform}/{app}.
	role.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Actions: jsii.Strings(
			"ecr:BatchCheckLayerAvailability",
			"ecr:BatchGetImage",
			"ecr:GetDownloadUrlForLayer",
			"ecr:InitiateLayerUpload",
			"ecr:UploadLayerPart",
			"ecr:CompleteLayerUpload",
			"ecr:PutImage",
		),
		Resources: jsii.Strings(
			*stack.FormatArn(&awscdk.ArnComponents{
				Service:      jsii.String("ecr"),
				Resource:     jsii.String("repository"),
				ResourceName: jsii.String(props.Core.AppName + "/*"),
				ArnFormat:    awscdk.ArnFormat_SLASH_RESOURCE_NAME,
			}),
		),
	}))
	role.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Actions:   jsii.Strings("ecr:GetAuthorizationToken"),
		Resources: jsii.Strings("*"),
	}))

	// Read the per-build GitHub token the control plane parked in SSM.
	role.AddToPolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Actions: jsii.Strings("ssm:GetParameters", "ssm:GetParameter"),
		Resources: jsii.Strings(
			*stack.FormatArn(&awscdk.ArnComponents{
				Service:      jsii.String("ssm"),
				Resource:     jsii.String("parameter"),
				ResourceName: jsii.String(trimLeadingSlash(ssm.BuildTokenPrefix()) + "/*"),
				ArnFormat:    awscdk.ArnFormat_SLASH_RESOURCE_NAME,
			}),
		),
	}))

	// Buildpack layer cache (node_modules, package caches) per app, synced
	// in before pack runs and back out after, so a rebuild on any host
	// starts warm. Stale caches expire; losing one only costs a slow build.
	cacheBucket := awss3.NewBucket(stack, jsii.String("BuildCache"), &awss3.BucketProps{
		BlockPublicAccess: awss3.BlockPublicAccess_BLOCK_ALL(),
		Encryption:        awss3.BucketEncryption_S3_MANAGED,
		EnforceSSL:        jsii.Bool(true),
		RemovalPolicy:     awscdk.RemovalPolicy_DESTROY,
		AutoDeleteObjects: jsii.Bool(true),
		LifecycleRules: &[]*awss3.LifecycleRule{{
			Expiration: awscdk.Duration_Days(jsii.Number(30)),
		}},
	})
	cacheBucket.GrantReadWrite(role, nil)

	project := awscodebuild.NewProject(stack, jsii.String("Project"), &awscodebuild.ProjectProps{
		ProjectName: jsii.String(props.Core.AppName + "-" + props.Core.Stage + "-build"),
		Description: jsii.String("Builds app images for " + props.Core.AppName + " (buildpacks or Dockerfile), scans them, pushes to ECR"),
		Role:        role,
		BuildSpec:   awscodebuild.BuildSpec_FromObjectToYaml(&spec),
		Environment: &awscodebuild.BuildEnvironment{
			BuildImage:  awscodebuild.LinuxBuildImage_STANDARD_7_0(),
			ComputeType: awscodebuild.ComputeType_MEDIUM,
			Privileged:  jsii.Bool(true), // docker daemon for pack / docker build
			EnvironmentVariables: &map[string]*awscodebuild.BuildEnvironmentVariable{
				"BUILD_CACHE_BUCKET": {Value: cacheBucket.BucketName()},
			},
		},
		Timeout:              awscdk.Duration_Minutes(jsii.Number(30)),
		QueuedTimeout:        awscdk.Duration_Minutes(jsii.Number(30)),
		ConcurrentBuildLimit: jsii.Number(3),
		Logging: &awscodebuild.LoggingOptions{
			CloudWatch: &awscodebuild.CloudWatchLoggingOptions{LogGroup: logGroup},
		},
		// Cache the buildpack builder image between builds on the same host.
		Cache: awscodebuild.Cache_Local(awscodebuild.LocalCacheMode_DOCKER_LAYER),
	})

	iconst.PutStringParam(stack, "SsmBuildProjectName", iconst.StringParamProps{Name: ssm.BuildProjectName(), Value: *project.ProjectName()})
	iconst.PutStringParam(stack, "SsmBuildLogGroup", iconst.StringParamProps{Name: ssm.BuildLogGroup(), Value: *logGroup.LogGroupName()})
	iconst.PutStringParam(stack, "SsmControlPlaneRepoUri", iconst.StringParamProps{Name: ssm.ControlPlaneRepoUri(), Value: *repo.RepositoryUri()})

	return &BuildStack{Stack: stack, Project: project, LogGroupName: *logGroup.LogGroupName()}
}

func loadBuildspec(path string) map[string]interface{} {
	abs, err := filepath.Abs(path)
	if err != nil {
		panic("buildspec path: " + err.Error())
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		panic("read buildspec " + abs + ": " + err.Error())
	}
	var spec map[string]interface{}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		panic("parse buildspec: " + err.Error())
	}
	return spec
}

func trimLeadingSlash(s string) string {
	if len(s) > 0 && s[0] == '/' {
		return s[1:]
	}
	return s
}
