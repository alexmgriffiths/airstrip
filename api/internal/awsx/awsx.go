// Package awsx wraps the handful of AWS calls the control plane makes behind
// small interfaces, so the deploy state machine can be tested with fakes and
// so every call site reads as an intent rather than an SDK invocation.
package awsx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"go.opentelemetry.io/contrib/instrumentation/github.com/aws/aws-sdk-go-v2/otelaws"
)

// Clients is the full set the control plane uses. Each field is an interface
// so tests can swap in fakes.
type Clients struct {
	Quotas     Quotas
	UsageQueue UsageQueue
	Workloads  Workloads
	SSM        SSM
	Build      Build
	Stacks     Stacks
	Images     Images
	Logs       Logs
	Secrets    Secrets
	Auth       Auth
	Buckets    Buckets
	Objects    Objects
	Metrics    Metrics
	Egress     Egress
	Tasks      Tasks
	Targets    Targets
	// Custom domains: ACM certificates and the shared listener's extra certificates.
	Certs     Certificates
	Listeners Listeners
	// The edge (docs/adr/0001): distribution tenants per hostname, the
	// key-value store the edge function reads, the sites bucket, an app's
	// functions, and direct ECS service updates. KeyValues is nil until
	// the control plane knows the store's ARN (WithKeyValues).
	Tenants   Tenants
	KeyValues KeyValues
	Sites     Sites
	Functions Functions
	Services  Services

	cfg aws.Config
}

// WithKeyValues wires the key-value store client for one store.
func (c *Clients) WithKeyValues(arn string) {
	if arn != "" {
		c.KeyValues = NewKeyValues(c.cfg, arn)
	}
}

// Load creates real clients from the default credential chain.
func Load(ctx context.Context, region string) (*Clients, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("aws config: %w", err)
	}
	// One span per AWS call (service, operation, request id), on every client.
	otelaws.AppendMiddlewares(&cfg.APIOptions)
	return &Clients{
		Quotas:     &quotaClient{cfn: cloudformation.NewFromConfig(cfg), lambda: lambda.NewFromConfig(cfg), ssm: ssm.NewFromConfig(cfg), s3: s3.NewFromConfig(cfg), ecs: ecs.NewFromConfig(cfg), elb: elbv2.NewFromConfig(cfg), quotas: servicequotas.NewFromConfig(cfg)},
		UsageQueue: &usageQueueClient{c: sqs.NewFromConfig(cfg)},
		Workloads:  &workloadClient{ecs: ecs.NewFromConfig(cfg), lambda: lambda.NewFromConfig(cfg), scheduler: scheduler.NewFromConfig(cfg)},
		SSM:        &ssmClient{c: ssm.NewFromConfig(cfg)},
		Build:      &buildClient{c: codebuild.NewFromConfig(cfg), iam: iam.NewFromConfig(cfg)},
		Stacks:     &stackClient{c: cloudformation.NewFromConfig(cfg)},
		Images:     &imageClient{c: ecr.NewFromConfig(cfg)},
		Logs:       &logClient{c: cloudwatchlogs.NewFromConfig(cfg)},
		Secrets:    &secretClient{c: secretsmanager.NewFromConfig(cfg)},
		Buckets:    &bucketClient{c: s3.NewFromConfig(cfg)},
		Objects:    newObjectClient(s3.NewFromConfig(cfg)),
		Metrics:    &metricClient{cw: cloudwatch.NewFromConfig(cfg), ecs: ecs.NewFromConfig(cfg)},
		Egress:     &egressClient{ecs: ecs.NewFromConfig(cfg), logs: cloudwatchlogs.NewFromConfig(cfg), ec2: ec2.NewFromConfig(cfg)},
		Tasks:      &taskClient{c: ecs.NewFromConfig(cfg)},
		Targets:    &targetClient{c: elbv2.NewFromConfig(cfg)},
		Certs:      &certClient{c: acm.NewFromConfig(cfg)},
		Listeners:  &listenerClient{c: elbv2.NewFromConfig(cfg)},
		Tenants:    &tenantClient{c: cloudfront.NewFromConfig(cfg)},
		Sites:      &siteClient{c: s3.NewFromConfig(cfg)},
		Functions:  &functionClient{c: lambda.NewFromConfig(cfg)},
		Services:   &serviceClient{c: ecs.NewFromConfig(cfg)},
		cfg:        cfg,
	}, nil
}

// ErrNotFound is returned by lookups for missing resources.
var ErrNotFound = errors.New("not found")

// --- SSM ---------------------------------------------------------------------

type SSM interface {
	PutSecure(ctx context.Context, name, value string, tags map[string]string) error
	// GetSecure reads one SecureString, decrypted. ErrNotFound if missing.
	GetSecure(ctx context.Context, name string) (string, error)
	Delete(ctx context.Context, name string) error
	DeleteByPrefix(ctx context.Context, prefix string) error
	ListNames(ctx context.Context, prefix string) ([]string, error)
}

type ssmClient struct{ c *ssm.Client }

func (s *ssmClient) PutSecure(ctx context.Context, name, value string, tags map[string]string) error {
	_, err := s.c.PutParameter(ctx, &ssm.PutParameterInput{
		Name:      aws.String(name),
		Value:     aws.String(value),
		Type:      ssmtypes.ParameterTypeSecureString,
		Overwrite: aws.Bool(true),
	})
	if err != nil {
		return err
	}
	if len(tags) > 0 {
		var t []ssmtypes.Tag
		for k, v := range tags {
			t = append(t, ssmtypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		_, _ = s.c.AddTagsToResource(ctx, &ssm.AddTagsToResourceInput{
			ResourceType: ssmtypes.ResourceTypeForTaggingParameter,
			ResourceId:   aws.String(name),
			Tags:         t,
		})
	}
	return nil
}

func (s *ssmClient) GetSecure(ctx context.Context, name string) (string, error) {
	out, err := s.c.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	var nf *ssmtypes.ParameterNotFound
	if errors.As(err, &nf) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return aws.ToString(out.Parameter.Value), nil
}

func (s *ssmClient) Delete(ctx context.Context, name string) error {
	_, err := s.c.DeleteParameter(ctx, &ssm.DeleteParameterInput{Name: aws.String(name)})
	var nf *ssmtypes.ParameterNotFound
	if errors.As(err, &nf) {
		return nil
	}
	return err
}

func (s *ssmClient) ListNames(ctx context.Context, prefix string) ([]string, error) {
	prefix = strings.TrimSuffix(prefix, "/") + "/"
	var names []string
	var next *string
	for {
		out, err := s.c.GetParametersByPath(ctx, &ssm.GetParametersByPathInput{
			Path:      aws.String(prefix),
			Recursive: aws.Bool(true),
			NextToken: next,
		})
		if err != nil {
			return nil, err
		}
		for _, p := range out.Parameters {
			names = append(names, aws.ToString(p.Name))
		}
		if out.NextToken == nil {
			return names, nil
		}
		next = out.NextToken
	}
}

func (s *ssmClient) DeleteByPrefix(ctx context.Context, prefix string) error {
	names, err := s.ListNames(ctx, prefix)
	if err != nil {
		return err
	}
	for i := 0; i < len(names); i += 10 {
		end := min(i+10, len(names))
		if _, err := s.c.DeleteParameters(ctx, &ssm.DeleteParametersInput{Names: names[i:end]}); err != nil {
			return err
		}
	}
	return nil
}

// --- CodeBuild ---------------------------------------------------------------

type BuildStatus string

const (
	BuildInProgress BuildStatus = "in_progress"
	BuildSucceeded  BuildStatus = "succeeded"
	BuildFailed     BuildStatus = "failed"
)

type BuildResult struct {
	Status      BuildStatus
	FailedPhase string // e.g. "BUILD", "POST_BUILD"
	LogGroup    string
	LogStream   string
	// Phases are CodeBuild's own phases with how long each took, in order
	// (QUEUED, PROVISIONING, INSTALL, PRE_BUILD, BUILD, POST_BUILD, ...):
	// where a deployment's time went, recorded on the deployment.
	Phases []BuildPhase
}

// BuildPhase is one CodeBuild phase and its duration.
type BuildPhase struct {
	Name    string
	Seconds int
}

type Build interface {
	// Start runs the project with env overrides. tokenParam names an SSM
	// SecureString whose value is exposed to the build as GITHUB_TOKEN.
	Start(ctx context.Context, project string, env map[string]string, tokenParam string) (buildID string, err error)
	Get(ctx context.Context, buildID string) (BuildResult, error)
	Stop(ctx context.Context, buildID string) error
}

type buildClient struct {
	c   *codebuild.Client
	iam *iam.Client
}

func (b *buildClient) Start(ctx context.Context, project string, env map[string]string, tokenParam string) (string, error) {
	role, err := b.buildRole(ctx, project, env, tokenParam)
	if err != nil {
		return "", err
	}
	var overrides []cbtypes.EnvironmentVariable
	for k, v := range env {
		if strings.HasPrefix(k, "BUILD_VAR_") {
			overrides = append(overrides, cbtypes.EnvironmentVariable{Name: aws.String("APP_BUILD_VAR_" + strings.TrimPrefix(k, "BUILD_VAR_")), Value: aws.String(v), Type: cbtypes.EnvironmentVariableTypeParameterStore})
			continue
		}
		overrides = append(overrides, cbtypes.EnvironmentVariable{
			Name: aws.String(k), Value: aws.String(v), Type: cbtypes.EnvironmentVariableTypePlaintext,
		})
	}
	overrides = append(overrides, cbtypes.EnvironmentVariable{
		Name: aws.String("GITHUB_TOKEN"), Value: aws.String(tokenParam), Type: cbtypes.EnvironmentVariableTypeParameterStore,
	})

	// Deterministic stream prefix prevents one build from spoofing another's
	// scan output. Retry IAM propagation without changing StartBuild's token.
	sort.Slice(overrides, func(i, j int) bool { return aws.ToString(overrides[i].Name) < aws.ToString(overrides[j].Name) })
	in := &codebuild.StartBuildInput{
		ProjectName: aws.String(project), ServiceRoleOverride: aws.String(role),
		IdempotencyToken: aws.String(env["BUILD_IDENTITY"]), EnvironmentVariablesOverride: overrides,
		LogsConfigOverride: &cbtypes.LogsConfig{CloudWatchLogs: &cbtypes.CloudWatchLogsConfig{Status: cbtypes.LogsConfigStatusTypeEnabled, GroupName: aws.String("/codebuild/" + strings.TrimSuffix(project, "-build")), StreamName: aws.String(env["BUILD_IDENTITY"])}},
	}
	var out *codebuild.StartBuildOutput
	for attempt := 0; attempt < 15; attempt++ {
		out, err = b.c.StartBuild(ctx, in)
		if err == nil {
			break
		}
		if !strings.Contains(err.Error(), "assume") && !strings.Contains(err.Error(), "authorized") {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if err != nil {
		b.deleteBuildRole(ctx, role)
		return "", err
	}
	return aws.ToString(out.Build.Id), nil
}

func (b *buildClient) Get(ctx context.Context, buildID string) (BuildResult, error) {
	out, err := b.c.BatchGetBuilds(ctx, &codebuild.BatchGetBuildsInput{Ids: []string{buildID}})
	if err != nil {
		return BuildResult{}, err
	}
	if len(out.Builds) == 0 {
		return BuildResult{}, ErrNotFound
	}
	bld := out.Builds[0]
	res := BuildResult{Status: BuildInProgress}
	if bld.Logs != nil {
		res.LogGroup = aws.ToString(bld.Logs.GroupName)
		res.LogStream = aws.ToString(bld.Logs.StreamName)
	}
	for _, ph := range bld.Phases {
		if ph.DurationInSeconds != nil {
			res.Phases = append(res.Phases, BuildPhase{Name: string(ph.PhaseType), Seconds: int(*ph.DurationInSeconds)})
		}
	}
	switch bld.BuildStatus {
	case cbtypes.StatusTypeSucceeded:
		res.Status = BuildSucceeded
	case cbtypes.StatusTypeFailed, cbtypes.StatusTypeFault, cbtypes.StatusTypeStopped, cbtypes.StatusTypeTimedOut:
		res.Status = BuildFailed
		for _, ph := range bld.Phases {
			if ph.PhaseStatus == cbtypes.StatusTypeFailed {
				res.FailedPhase = string(ph.PhaseType)
			}
		}
	}
	if res.Status != BuildInProgress {
		b.deleteBuildRole(ctx, aws.ToString(bld.ServiceRole))
	}
	return res, nil
}

func (b *buildClient) Stop(ctx context.Context, buildID string) error {
	out, err := b.c.StopBuild(ctx, &codebuild.StopBuildInput{Id: aws.String(buildID)})
	if err == nil && out.Build != nil {
		b.deleteBuildRole(ctx, aws.ToString(out.Build.ServiceRole))
	}
	return err
}

// --- CloudFormation ----------------------------------------------------------

type StackState string

const (
	StackMissing    StackState = "missing"
	StackInProgress StackState = "in_progress"
	StackComplete   StackState = "complete"
	StackFailed     StackState = "failed"
)

type StackStatus struct {
	State  StackState
	Raw    string // e.g. UPDATE_ROLLBACK_COMPLETE
	Reason string
}

type Stacks interface {
	// Deploy creates or updates the stack. It returns changed=false when the
	// template and parameters were already in effect.
	Deploy(ctx context.Context, name, template, roleArn string, tags map[string]string) (changed bool, err error)
	Status(ctx context.Context, name string) (StackStatus, error)
	Delete(ctx context.Context, name string) error
	// LastFailure is why the most recently deleted stack of this name
	// failed, for a first creation that CloudFormation cleaned up between
	// two polls. "" when there is no such stack or no failure on record.
	LastFailure(ctx context.Context, name string) string
	// ResourceID is the physical id of one resource in the stack (a target
	// group ARN, a service ARN), or "" while it does not exist yet.
	ResourceID(ctx context.Context, name, logicalID string) (string, error)
	// CancelUpdate asks CloudFormation to roll an in-progress update back.
	CancelUpdate(ctx context.Context, name string) error
	// Outputs are the stack's outputs by name; empty while it does not exist.
	Outputs(ctx context.Context, name string) (map[string]string, error)
}

type stackClient struct{ c *cloudformation.Client }

func (s *stackClient) Outputs(ctx context.Context, name string) (map[string]string, error) {
	out, err := s.c.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(name)})
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return map[string]string{}, nil
		}
		return nil, err
	}
	res := map[string]string{}
	for _, st := range out.Stacks {
		for _, o := range st.Outputs {
			res[aws.ToString(o.OutputKey)] = aws.ToString(o.OutputValue)
		}
	}
	return res, nil
}

func (s *stackClient) CancelUpdate(ctx context.Context, name string) error {
	_, err := s.c.CancelUpdateStack(ctx, &cloudformation.CancelUpdateStackInput{StackName: aws.String(name)})
	return err
}

func (s *stackClient) ResourceID(ctx context.Context, name, logicalID string) (string, error) {
	out, err := s.c.DescribeStackResource(ctx, &cloudformation.DescribeStackResourceInput{StackName: aws.String(name), LogicalResourceId: aws.String(logicalID)})
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return "", nil
		}
		return "", err
	}
	if out.StackResourceDetail == nil {
		return "", nil
	}
	return aws.ToString(out.StackResourceDetail.PhysicalResourceId), nil
}

func (s *stackClient) LastFailure(ctx context.Context, name string) string {
	// ListStacks is newest-first and includes deleted stacks for 90 days.
	in := &cloudformation.ListStacksInput{StackStatusFilter: []cfntypes.StackStatus{cfntypes.StackStatusDeleteComplete}}
	for page := 0; page < 20; page++ {
		out, err := s.c.ListStacks(ctx, in)
		if err != nil {
			return ""
		}
		for _, st := range out.StackSummaries {
			if aws.ToString(st.StackName) == name {
				return s.failureReason(ctx, aws.ToString(st.StackId))
			}
		}
		if out.NextToken == nil {
			break
		}
		in.NextToken = out.NextToken
	}
	return ""
}

func (s *stackClient) Deploy(ctx context.Context, name, template, roleArn string, tags map[string]string) (bool, error) {
	var cfTags []cfntypes.Tag
	for k, v := range tags {
		cfTags = append(cfTags, cfntypes.Tag{Key: aws.String(k), Value: aws.String(v)})
	}
	st, err := s.Status(ctx, name)
	if err != nil {
		return false, err
	}
	caps := []cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam}
	if st.State == StackMissing {
		_, err = s.c.CreateStack(ctx, &cloudformation.CreateStackInput{
			StackName:    aws.String(name),
			TemplateBody: aws.String(template),
			RoleARN:      aws.String(roleArn),
			Capabilities: caps,
			Tags:         cfTags,
			OnFailure:    cfntypes.OnFailureDelete,
		})
		return true, err
	}
	if st.State == StackInProgress {
		return false, errors.New("stack operation already in progress")
	}
	if st.Raw == "ROLLBACK_COMPLETE" {
		// A stack that failed on creation cannot be updated; clear it so the
		// next attempt can create it fresh.
		_, _ = s.c.DeleteStack(ctx, &cloudformation.DeleteStackInput{StackName: aws.String(name)})
		return false, errors.New("a previous failed creation is being cleaned up; deploy again in a minute")
	}
	_, err = s.c.UpdateStack(ctx, &cloudformation.UpdateStackInput{
		StackName:    aws.String(name),
		TemplateBody: aws.String(template),
		RoleARN:      aws.String(roleArn),
		Capabilities: caps,
		Tags:         cfTags,
	})
	if err != nil {
		if strings.Contains(err.Error(), "No updates are to be performed") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *stackClient) Status(ctx context.Context, name string) (StackStatus, error) {
	out, err := s.c.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(name)})
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return StackStatus{State: StackMissing}, nil
		}
		return StackStatus{}, err
	}
	if len(out.Stacks) == 0 {
		return StackStatus{State: StackMissing}, nil
	}
	st := out.Stacks[0]
	raw := string(st.StackStatus)
	res := StackStatus{Raw: raw, Reason: aws.ToString(st.StackStatusReason)}
	switch {
	case strings.HasSuffix(raw, "_IN_PROGRESS"):
		res.State = StackInProgress
		// A failed creation (OnFailure=DELETE) passes through
		// DELETE_IN_PROGRESS; grab the reason while the events still exist.
		if strings.HasPrefix(raw, "DELETE_") || strings.Contains(raw, "ROLLBACK_") {
			res.Reason = s.failureReason(ctx, name)
		}
	case raw == "CREATE_COMPLETE", raw == "UPDATE_COMPLETE", raw == "IMPORT_COMPLETE":
		res.State = StackComplete
	case raw == "DELETE_COMPLETE":
		res.State = StackMissing
	default:
		// ROLLBACK_COMPLETE, UPDATE_ROLLBACK_COMPLETE, *_FAILED
		res.State = StackFailed
		if res.Reason == "" {
			res.Reason = s.failureReason(ctx, name)
		}
	}
	return res, nil
}

// failureReason digs the first resource-level failure out of the events so
// the UI can show "health checks failed" instead of "rollback complete".
func (s *stackClient) failureReason(ctx context.Context, name string) string {
	out, err := s.c.DescribeStackEvents(ctx, &cloudformation.DescribeStackEventsInput{StackName: aws.String(name)})
	if err != nil {
		return ""
	}
	var reason string
	for _, ev := range out.StackEvents {
		st := string(ev.ResourceStatus)
		if strings.HasSuffix(st, "_FAILED") && ev.ResourceStatusReason != nil {
			r := aws.ToString(ev.ResourceStatusReason)
			if strings.Contains(r, "cancelled") {
				continue
			}
			reason = aws.ToString(ev.LogicalResourceId) + ": " + r // oldest failure wins; events are newest-first
		}
	}
	return reason
}

func (s *stackClient) Delete(ctx context.Context, name string) error {
	_, err := s.c.DeleteStack(ctx, &cloudformation.DeleteStackInput{StackName: aws.String(name)})
	return err
}

// --- ECR ---------------------------------------------------------------------

type Images interface {
	EnsureRepo(ctx context.Context, name string, tags map[string]string) (uri string, err error)
	DeleteRepo(ctx context.Context, name string) error
	// Digest returns "{repoUri}@sha256:..." for an image tag.
	Digest(ctx context.Context, name, tag string) (string, error)
}

type imageClient struct{ c *ecr.Client }

func (i *imageClient) EnsureRepo(ctx context.Context, name string, tags map[string]string) (string, error) {
	desc, err := i.c.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{RepositoryNames: []string{name}})
	if err == nil && len(desc.Repositories) > 0 {
		return aws.ToString(desc.Repositories[0].RepositoryUri), nil
	}
	var t []ecrtypes.Tag
	for k, v := range tags {
		t = append(t, ecrtypes.Tag{Key: aws.String(k), Value: aws.String(v)})
	}
	out, err := i.c.CreateRepository(ctx, &ecr.CreateRepositoryInput{
		RepositoryName:             aws.String(name),
		ImageScanningConfiguration: &ecrtypes.ImageScanningConfiguration{ScanOnPush: true},
		ImageTagMutability:         ecrtypes.ImageTagMutabilityImmutable,
		Tags:                       t,
	})
	if err != nil {
		return "", err
	}
	// Keep the last 20 images; app repos should never grow unbounded.
	_, _ = i.c.PutLifecyclePolicy(ctx, &ecr.PutLifecyclePolicyInput{
		RepositoryName:      aws.String(name),
		LifecyclePolicyText: aws.String(`{"rules":[{"rulePriority":1,"description":"keep last 20","selection":{"tagStatus":"any","countType":"imageCountMoreThan","countNumber":20},"action":{"type":"expire"}}]}`),
	})
	return aws.ToString(out.Repository.RepositoryUri), nil
}

func (i *imageClient) DeleteRepo(ctx context.Context, name string) error {
	_, err := i.c.DeleteRepository(ctx, &ecr.DeleteRepositoryInput{RepositoryName: aws.String(name), Force: true})
	var nf *ecrtypes.RepositoryNotFoundException
	if errors.As(err, &nf) {
		return nil
	}
	return err
}

func (i *imageClient) Digest(ctx context.Context, name, tag string) (string, error) {
	out, err := i.c.DescribeImages(ctx, &ecr.DescribeImagesInput{
		RepositoryName: aws.String(name),
		ImageIds:       []ecrtypes.ImageIdentifier{{ImageTag: aws.String(tag)}},
	})
	if err != nil {
		return "", err
	}
	if len(out.ImageDetails) == 0 {
		return "", ErrNotFound
	}
	d := out.ImageDetails[0]
	desc, err := i.c.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{RepositoryNames: []string{name}})
	if err != nil || len(desc.Repositories) == 0 {
		return "", fmt.Errorf("describe repository: %w", err)
	}
	return aws.ToString(desc.Repositories[0].RepositoryUri) + "@" + aws.ToString(d.ImageDigest), nil
}

// --- CloudWatch Logs ---------------------------------------------------------

type LogLine struct {
	Time    time.Time
	Message string
}

type Logs interface {
	// Filter returns lines from a group (optionally one stream prefix) after
	// `since`, oldest first, up to limit.
	Filter(ctx context.Context, group, streamPrefix string, since time.Time, limit int) ([]LogLine, error)
	// Latest returns the most recent lines across the newest streams under a
	// prefix, oldest first. Used for the first load, where Filter would start
	// at the beginning of retention.
	Latest(ctx context.Context, group, streamPrefix string, limit int) ([]LogLine, error)
	// Stream returns lines from one exact stream, oldest first.
	Stream(ctx context.Context, group, stream string, limit int) ([]LogLine, error)
	// Grep returns the lines of one stream that match a CloudWatch filter
	// pattern, oldest first. For picking a few marker lines out of a long
	// build log without paging through all of it.
	Grep(ctx context.Context, group, stream, pattern string, limit int) ([]LogLine, error)
}

type logClient struct{ c *cloudwatchlogs.Client }

// CloudWatch pages are not full: both FilterLogEvents and GetLogEvents may
// return fewer events than asked, including none, while a token says there
// is more. Every call here follows the token until it has enough or the
// service says it is done, with a page cap so a huge stream cannot spin.
const maxLogPages = 40

func isMissingLogGroup(err error) bool {
	return err != nil && strings.Contains(err.Error(), "ResourceNotFoundException")
}

func toLines(events []cwtypes.FilteredLogEvent) []LogLine {
	lines := make([]LogLine, 0, len(events))
	for _, ev := range events {
		lines = append(lines, LogLine{Time: time.UnixMilli(aws.ToInt64(ev.Timestamp)), Message: strings.TrimRight(aws.ToString(ev.Message), "\n")})
	}
	return lines
}

func outputToLines(events []cwtypes.OutputLogEvent) []LogLine {
	lines := make([]LogLine, 0, len(events))
	for _, ev := range events {
		lines = append(lines, LogLine{Time: time.UnixMilli(aws.ToInt64(ev.Timestamp)), Message: strings.TrimRight(aws.ToString(ev.Message), "\n")})
	}
	return lines
}

func (l *logClient) Filter(ctx context.Context, group, streamPrefix string, since time.Time, limit int) ([]LogLine, error) {
	in := &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName: aws.String(group),
		Limit:        aws.Int32(int32(limit)),
	}
	if streamPrefix != "" {
		in.LogStreamNamePrefix = aws.String(streamPrefix)
	}
	if !since.IsZero() {
		in.StartTime = aws.Int64(since.UnixMilli() + 1)
	}
	var lines []LogLine
	for page := 0; page < maxLogPages; page++ {
		out, err := l.c.FilterLogEvents(ctx, in)
		if err != nil {
			if isMissingLogGroup(err) {
				return nil, nil
			}
			return nil, err
		}
		lines = append(lines, toLines(out.Events)...)
		if out.NextToken == nil || len(lines) >= limit {
			break
		}
		in.NextToken = out.NextToken
	}
	if len(lines) > limit {
		lines = lines[:limit]
	}
	return lines, nil
}

func (l *logClient) Latest(ctx context.Context, group, streamPrefix string, limit int) ([]LogLine, error) {
	// The newest few streams: with rolling deployments there is one per
	// task, and the current and previous tasks cover what people want to see.
	in := &cloudwatchlogs.DescribeLogStreamsInput{
		LogGroupName: aws.String(group),
		OrderBy:      cwtypes.OrderByLastEventTime,
		Descending:   aws.Bool(true),
		Limit:        aws.Int32(3),
	}
	streams, err := l.c.DescribeLogStreams(ctx, in)
	if err != nil {
		if isMissingLogGroup(err) {
			return nil, nil
		}
		return nil, err
	}
	var lines []LogLine
	for _, st := range streams.LogStreams {
		name := aws.ToString(st.LogStreamName)
		if streamPrefix != "" && !strings.HasPrefix(name, streamPrefix) {
			continue
		}
		tail, err := l.tail(ctx, group, name, limit)
		if err != nil {
			return nil, err
		}
		lines = append(lines, tail...)
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Time.Before(lines[j].Time) })
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines, nil
}

// tail reads the last `limit` events of one stream, walking backwards until
// the token stops changing.
func (l *logClient) tail(ctx context.Context, group, stream string, limit int) ([]LogLine, error) {
	in := &cloudwatchlogs.GetLogEventsInput{
		LogGroupName:  aws.String(group),
		LogStreamName: aws.String(stream),
		Limit:         aws.Int32(int32(limit)),
		StartFromHead: aws.Bool(false),
	}
	var lines []LogLine
	prev := ""
	for page := 0; page < maxLogPages; page++ {
		out, err := l.c.GetLogEvents(ctx, in)
		if err != nil {
			if isMissingLogGroup(err) {
				return nil, nil
			}
			return nil, err
		}
		lines = append(outputToLines(out.Events), lines...)
		next := aws.ToString(out.NextBackwardToken)
		if next == "" || next == prev || len(lines) >= limit {
			break
		}
		prev = next
		in.NextToken = out.NextBackwardToken
	}
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines, nil
}

func (l *logClient) Grep(ctx context.Context, group, stream, pattern string, limit int) ([]LogLine, error) {
	in := &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName:   aws.String(group),
		LogStreamNames: []string{stream},
		FilterPattern:  aws.String(pattern),
		Limit:          aws.Int32(int32(limit)),
	}
	var lines []LogLine
	for page := 0; page < maxLogPages; page++ {
		out, err := l.c.FilterLogEvents(ctx, in)
		if err != nil {
			if isMissingLogGroup(err) {
				return nil, nil
			}
			return nil, err
		}
		for _, e := range out.Events {
			lines = append(lines, LogLine{Time: time.UnixMilli(aws.ToInt64(e.Timestamp)), Message: aws.ToString(e.Message)})
		}
		if out.NextToken == nil || len(lines) >= limit {
			break
		}
		in.NextToken = out.NextToken
	}
	if len(lines) > limit {
		lines = lines[:limit]
	}
	return lines, nil
}

func (l *logClient) Stream(ctx context.Context, group, stream string, limit int) ([]LogLine, error) {
	in := &cloudwatchlogs.GetLogEventsInput{
		LogGroupName:  aws.String(group),
		LogStreamName: aws.String(stream),
		Limit:         aws.Int32(int32(limit)),
		StartFromHead: aws.Bool(true),
	}
	var lines []LogLine
	prev := ""
	for page := 0; page < maxLogPages; page++ {
		out, err := l.c.GetLogEvents(ctx, in)
		if err != nil {
			if isMissingLogGroup(err) {
				return nil, nil
			}
			return nil, err
		}
		lines = append(lines, outputToLines(out.Events)...)
		// The forward token repeats itself at the end of the stream.
		next := aws.ToString(out.NextForwardToken)
		if next == "" || next == prev || len(lines) >= limit {
			break
		}
		prev = next
		in.NextToken = out.NextForwardToken
	}
	if len(lines) > limit {
		lines = lines[:limit]
	}
	return lines, nil
}

// --- Secrets Manager ---------------------------------------------------------

type Secrets interface {
	GetJSON(ctx context.Context, arn string) (map[string]string, error)
}

type secretClient struct{ c *secretsmanager.Client }

func (s *secretClient) GetJSON(ctx context.Context, arn string) (map[string]string, error) {
	out, err := s.c.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(arn)})
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(aws.ToString(out.SecretString)), &m); err != nil {
		return nil, err
	}
	res := map[string]string{}
	for k, v := range m {
		res[k] = fmt.Sprint(v)
	}
	return res, nil
}
