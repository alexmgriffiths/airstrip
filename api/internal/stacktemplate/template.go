// Package stacktemplate renders the CloudFormation template for one app.
//
// Every app gets the same shape: a security group, a task role that can read
// only its own SSM prefix, an execution role, a Fargate task definition, a
// target group and host-header listener rule on the shared ALB, and a
// service with a deployment circuit breaker. Rendering is pure: the same
// Spec always yields the same JSON, which is what lets CloudFormation report
// "no changes" when only a redeploy was requested.
package stacktemplate

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"airstrip/api/internal/domain"
)

// Spec is everything the template needs. The control plane fills it from the
// app record plus the platform configuration it was booted with.
type Spec struct {
	Generation string
	Platform   string // the platform slug; names the stack, log group, env prefix
	Stage      string // "sandbox"
	AppSlug    string // the app's infrastructure name; every resource derives from it
	Hostname   string // {slug}.{baseDomain}
	ImageURI   string // {registry}/{platform}/{app}@sha256:...

	Port       int
	HealthPath string
	CPU        int
	MemoryMB   int
	Replicas   int
	// Tier picks the capacity provider: "reliable" runs on on-demand
	// Fargate; anything else (the default, "standard") on Fargate Spot.
	Tier string

	// Platform wiring.
	Region           string
	AccountID        string
	VpcID            string
	SubnetIDs        []string
	ClusterName      string
	ListenerArn      string
	AlbSgID          string
	DbSgID           string // ingress added only when HasDatabase
	HasDatabase      bool
	HasCache         bool   // add a Redis sidecar container
	RequireAuth      bool   // ALB authenticate-oidc before forwarding
	HasStorage       bool   // private S3 bucket + scoped task-role policy
	StorageRetention int    // days; 0 = no expiry
	ConsoleOrigin    string // control plane origin; the Storage tab uploads to the bucket from it
	// Sign-in gating via ALB authenticate-oidc against the self-hosted Dex
	// broker. The client secret is a Secrets Manager ARN resolved by
	// CloudFormation at deploy time, so it never appears in the template.
	OIDCIssuer          string // https://dex.{baseDomain}
	OIDCClientID        string // the shared Dex client id
	OIDCClientSecretArn string // Secrets Manager ARN of the client secret
	RulePriority        int
	RuntimeParamPrefix  string   // immutable secret snapshot; role permissions remain app-scoped
	SSMParamPrefix      string   // /{platform}/{stage}/apps/{app}
	SecretKeys          []string // env var names, one SSM SecureString each
	LogRetentionDay     int
	// Jobs are commands run inside the app's image on a schedule: one
	// EventBridge Scheduler schedule each, starting a one-off task from the
	// same task definition (same image, variables, database, roles).
	Jobs []Job
	// Headless: a job app. No target group, no listener rule, no running
	// task; the stack exists to hold the task definition the schedules use.
	Headless bool
	// CABundlePath is where the build put the RDS certificate bundle inside
	// the image, so TLS to the shared Postgres verifies instead of failing
	// (Node's pg checks the chain; nothing else does). "" leaves it out.
	CABundlePath string
	// ExtraHosts are the app's active custom domains, matched by the
	// listener rule alongside Hostname. The rule's host-header condition
	// takes at most MaxRuleHosts values in total (an AWS quota).
	ExtraHosts []string

	// Runtime picks the template shape: container (the default, a Fargate
	// service behind the load balancer) or serverless (the adapter's
	// functions, see serverless.go). A static app has no stack.
	Runtime    domain.Runtime
	Serverless Serverless
}

// MaxRuleHosts is the AWS quota for values in one rule's host-header
// condition: the platform hostname plus up to four custom domains.
const MaxRuleHosts = 5

// RuleHosts is the sorted, de-duplicated host list the listener rule
// matches: Hostname plus ExtraHosts.
func (s Spec) RuleHosts() []string {
	seen := map[string]bool{s.Hostname: true}
	hosts := []string{s.Hostname}
	for _, h := range s.ExtraHosts {
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	return hosts
}

// Capacity providers the platform cluster offers.
const (
	CapacityFargate     = "FARGATE"
	CapacityFargateSpot = "FARGATE_SPOT"
)

// capacityProvider is what the tier maps to. Only "reliable" leaves Spot.
func (s Spec) capacityProvider() string {
	if s.Tier == "reliable" {
		return CapacityFargate
	}
	return CapacityFargateSpot
}

// Job is one scheduled command.
type Job struct {
	Name     string   // slug, unique per app
	Schedule string   // EventBridge expression: cron(...) or rate(...)
	Command  []string // container command override; empty runs the image as is
	Enabled  bool
}

// JobGroup is the ECS task group a job's tasks run under, which is how the
// control plane tells job tasks from service tasks (group "service:...").
func JobGroup(job string) string { return "job:" + job }

// StackName is the CloudFormation stack name for an app.
func StackName(platform, app string) string { return platform + "-app-" + app }

// Render returns the template as JSON.
func Render(s Spec) (string, error) {
	if s.LogRetentionDay == 0 {
		s.LogRetentionDay = 14
	}
	if s.HealthPath == "" {
		s.HealthPath = "/"
	}
	if s.Runtime.OrDefault() == domain.RuntimeServerless {
		resources, outs := renderServerless(s)
		tmpl := map[string]any{
			"AWSTemplateFormatVersion": "2010-09-09",
			"Description":              fmt.Sprintf("%s app %s, serverless (managed by the %s control plane; do not edit by hand)", s.Platform, s.AppSlug, s.Platform),
			"Resources":                resources,
			"Outputs":                  outs,
		}
		b, err := json.MarshalIndent(tmpl, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	keys := append([]string(nil), s.SecretKeys...)
	sort.Strings(keys)

	tags := []map[string]string{
		{"Key": "platform", "Value": s.Platform},
		{"Key": "stage", "Value": s.Stage},
		{"Key": "app", "Value": s.AppSlug},
	}

	paramArn := func(key string) string {
		return fmt.Sprintf("arn:aws:ssm:%s:%s:parameter%s/%s", s.Region, s.AccountID, runtimeParamPrefix(s), key)
	}

	env := []map[string]string{
		{"Name": "PORT", "Value": fmt.Sprint(s.Port)},
		{"Name": s.EnvPrefix() + "_APP", "Value": s.AppSlug},
		{"Name": s.EnvPrefix() + "_URL", "Value": "https://" + s.Hostname},
		{"Name": "NODE_ENV", "Value": "production"},
	}
	if s.HasCache {
		env = append(env, map[string]string{"Name": "REDIS_URL", "Value": "redis://localhost:6379"})
	}
	if s.CABundlePath != "" {
		env = append(env,
			// Node adds these to its trust store; libpq-based drivers read
			// PGSSLROOTCERT when asked to verify.
			map[string]string{"Name": "NODE_EXTRA_CA_CERTS", "Value": s.CABundlePath},
			map[string]string{"Name": "PGSSLROOTCERT", "Value": s.CABundlePath},
		)
	}
	bucket := BucketName(s.Platform, s.AppSlug, s.AccountID)
	if s.HasStorage {
		env = append(env,
			map[string]string{"Name": "S3_BUCKET", "Value": bucket},
			map[string]string{"Name": "S3_REGION", "Value": s.Region},
		)
	}

	secrets := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		secrets = append(secrets, map[string]string{"Name": k, "ValueFrom": paramArn(k)})
	}

	logGroupName := "/ecs/" + s.Platform + "/" + s.ResourceSlug()
	roleName := s.Platform + "-app-" + s.ResourceSlug()

	resources := map[string]any{
		"LogGroup": map[string]any{
			"Type": "AWS::Logs::LogGroup",
			"Properties": map[string]any{
				"LogGroupName":    logGroupName,
				"RetentionInDays": s.LogRetentionDay,
				"Tags":            tags,
			},
		},
		"SecurityGroup": map[string]any{
			"Type": "AWS::EC2::SecurityGroup",
			"Properties": map[string]any{
				"GroupDescription": s.Platform + " app " + s.AppSlug,
				"VpcId":            s.VpcID,
				"SecurityGroupIngress": []map[string]any{{
					"IpProtocol":            "tcp",
					"FromPort":              s.Port,
					"ToPort":                s.Port,
					"SourceSecurityGroupId": s.AlbSgID,
					"Description":           "from ALB",
				}},
				"SecurityGroupEgress": []map[string]any{{
					"IpProtocol":  "-1",
					"CidrIp":      "0.0.0.0/0",
					"Description": "egress via NAT",
				}},
				"Tags": tags,
			},
		},
		"TaskRole": map[string]any{
			"Type": "AWS::IAM::Role",
			"Properties": map[string]any{
				"RoleName": roleName + "-task",
				"AssumeRolePolicyDocument": map[string]any{
					"Version": "2012-10-17",
					"Statement": []map[string]any{{
						"Effect":    "Allow",
						"Principal": map[string]any{"Service": "ecs-tasks.amazonaws.com"},
						"Action":    "sts:AssumeRole",
					}},
				},
				// Deliberately no policies: apps get no AWS permissions. If a
				// future feature needs one (S3 bucket per app, say) it gets
				// added here, scoped to the app.
				"Tags": tags,
			},
		},
		"ExecutionRole": map[string]any{
			"Type": "AWS::IAM::Role",
			"Properties": map[string]any{
				"RoleName": roleName + "-exec",
				"AssumeRolePolicyDocument": map[string]any{
					"Version": "2012-10-17",
					"Statement": []map[string]any{{
						"Effect":    "Allow",
						"Principal": map[string]any{"Service": "ecs-tasks.amazonaws.com"},
						"Action":    "sts:AssumeRole",
					}},
				},
				"ManagedPolicyArns": []string{"arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"},
				"Policies": []map[string]any{{
					"PolicyName": "read-own-secrets",
					"PolicyDocument": map[string]any{
						"Version": "2012-10-17",
						"Statement": []map[string]any{{
							"Effect":   "Allow",
							"Action":   []string{"ssm:GetParameters"},
							"Resource": fmt.Sprintf("arn:aws:ssm:%s:%s:parameter%s/*", s.Region, s.AccountID, s.SSMParamPrefix),
						}},
					},
				}},
				"Tags": tags,
			},
		},
		"TaskDefinition": map[string]any{
			"Type":      "AWS::ECS::TaskDefinition",
			"DependsOn": []string{"LogGroup"},
			"Properties": map[string]any{
				"Family":                  roleName,
				"Cpu":                     fmt.Sprint(s.CPU),
				"Memory":                  fmt.Sprint(s.MemoryMB),
				"NetworkMode":             "awsvpc",
				"RequiresCompatibilities": []string{"FARGATE"},
				"RuntimePlatform":         map[string]string{"CpuArchitecture": "X86_64", "OperatingSystemFamily": "LINUX"},
				"ExecutionRoleArn":        ref("ExecutionRole", "Arn"),
				"TaskRoleArn":             ref("TaskRole", "Arn"),
				"ContainerDefinitions":    containers(s, env, secrets, logGroupName),
			},
		},
		"TargetGroup": map[string]any{
			"Type": "AWS::ElasticLoadBalancingV2::TargetGroup",
			"Properties": map[string]any{
				"TargetType":                 "ip",
				"Protocol":                   "HTTP",
				"Port":                       s.Port,
				"VpcId":                      s.VpcID,
				"HealthCheckPath":            s.HealthPath,
				"HealthCheckIntervalSeconds": 30,
				"HealthCheckTimeoutSeconds":  5,
				"HealthyThresholdCount":      2,
				"UnhealthyThresholdCount":    3,
				"Matcher":                    map[string]string{"HttpCode": "200-399"},
				"TargetGroupAttributes": []map[string]string{
					{"Key": "deregistration_delay.timeout_seconds", "Value": "15"},
				},
				"Tags": tags,
			},
		},
		"ListenerRule": map[string]any{
			"Type": "AWS::ElasticLoadBalancingV2::ListenerRule",
			"Properties": map[string]any{
				"ListenerArn": s.ListenerArn,
				"Priority":    s.RulePriority,
				"Conditions": []map[string]any{{
					"Field":            "host-header",
					"HostHeaderConfig": map[string]any{"Values": s.RuleHosts()},
				}},
				"Actions": ruleActions(s),
			},
		},
		"Service": map[string]any{
			"Type":      "AWS::ECS::Service",
			"DependsOn": []string{"ListenerRule"},
			"Properties": map[string]any{
				"ServiceName": roleName,
				"Cluster":     s.ClusterName,
				// Standard tier is Spot: same per-task isolation, roughly a
				// third of the price, and ECS restarts a reclaimed task.
				// Reliable is on-demand Fargate.
				"CapacityProviderStrategy": []map[string]any{{"CapacityProvider": s.capacityProvider(), "Weight": 1, "Base": 0}},
				"TaskDefinition":           ref("TaskDefinition", ""),
				"DesiredCount":             s.Replicas,
				// Start the new task before stopping the old one, so a push
				// never takes the app offline; the circuit breaker still
				// rolls back if the new task never turns healthy.
				"DeploymentConfiguration": map[string]any{
					"MinimumHealthyPercent":    100,
					"MaximumPercent":           200,
					"DeploymentCircuitBreaker": map[string]bool{"Enable": true, "Rollback": true},
				},
				"HealthCheckGracePeriodSeconds": 60,
				"EnableExecuteCommand":          false,
				"PropagateTags":                 "SERVICE",
				"NetworkConfiguration": map[string]any{
					"AwsvpcConfiguration": map[string]any{
						"AssignPublicIp": "DISABLED",
						"Subnets":        s.SubnetIDs,
						"SecurityGroups": []any{ref("SecurityGroup", "GroupId")},
					},
				},
				"LoadBalancers": []map[string]any{{
					"ContainerName":  "app",
					"ContainerPort":  s.Port,
					"TargetGroupArn": ref("TargetGroup", ""),
				}},
				"Tags": tags,
			},
		},
	}

	if s.HasStorage {
		props := map[string]any{
			"BucketName": bucket,
			"PublicAccessBlockConfiguration": map[string]bool{
				"BlockPublicAcls": true, "BlockPublicPolicy": true, "IgnorePublicAcls": true, "RestrictPublicBuckets": true,
			},
			"OwnershipControls": map[string]any{"Rules": []map[string]string{{"ObjectOwnership": "BucketOwnerEnforced"}}},
			"BucketEncryption": map[string]any{"ServerSideEncryptionConfiguration": []map[string]any{{
				"ServerSideEncryptionByDefault": map[string]string{"SSEAlgorithm": "AES256"},
			}}},
			"Tags": tags,
		}
		if s.ConsoleOrigin != "" {
			// The Storage tab in the control plane uploads and downloads with
			// presigned URLs straight from the browser, which needs CORS on
			// the bucket for exactly that origin. No wildcard.
			props["CorsConfiguration"] = map[string]any{"CorsRules": []map[string]any{{
				"AllowedOrigins": []string{s.ConsoleOrigin},
				"AllowedMethods": []string{"GET", "PUT", "HEAD"},
				"AllowedHeaders": []string{"*"},
				"ExposedHeaders": []string{"ETag"},
				"MaxAge":         3000,
			}}}
		}
		// Versioning so an overwrite or a delete from the Storage tab (or a
		// buggy app) can be undone for 30 days; older versions expire so the
		// bucket does not grow without bound. The retention rule, when set,
		// still expires current objects after the chosen number of days.
		props["VersioningConfiguration"] = map[string]string{"Status": "Enabled"}
		expire := map[string]any{
			"Id": "expire", "Status": "Enabled",
			"NoncurrentVersionExpiration":    map[string]int{"NoncurrentDays": 30},
			"AbortIncompleteMultipartUpload": map[string]int{"DaysAfterInitiation": 7},
		}
		if s.StorageRetention > 0 {
			expire["ExpirationInDays"] = s.StorageRetention
		}
		props["LifecycleConfiguration"] = map[string]any{"Rules": []map[string]any{expire}}
		// Retained on stack delete: the control plane empties and removes it
		// unless the app chose "keep forever".
		resources["Bucket"] = map[string]any{"Type": "AWS::S3::Bucket", "DeletionPolicy": "Retain", "UpdateReplacePolicy": "Retain", "Properties": props}
		resources["TaskRole"].(map[string]any)["Properties"].(map[string]any)["Policies"] = []map[string]any{{
			"PolicyName": "app-bucket",
			"PolicyDocument": map[string]any{
				"Version": "2012-10-17",
				"Statement": []map[string]any{
					{"Effect": "Allow", "Action": []string{"s3:ListBucket", "s3:GetBucketLocation"}, "Resource": "arn:aws:s3:::" + bucket},
					// No DeleteObjectVersion: the app can hide an object, not erase its history.
					{"Effect": "Allow", "Action": []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"}, "Resource": "arn:aws:s3:::" + bucket + "/*"},
				},
			},
		}}
	}

	if len(s.Jobs) > 0 {
		addJobs(s, resources, roleName, tags)
	}
	if s.Headless {
		delete(resources, "TargetGroup")
		delete(resources, "ListenerRule")
		svc := resources["Service"].(map[string]any)
		delete(svc, "DependsOn")
		props := svc["Properties"].(map[string]any)
		delete(props, "LoadBalancers")
		delete(props, "HealthCheckGracePeriodSeconds")
		props["DesiredCount"] = 0
		delete(resources, "SecurityGroup")
		resources["SecurityGroup"] = map[string]any{
			"Type": "AWS::EC2::SecurityGroup",
			"Properties": map[string]any{
				"GroupDescription": s.Platform + " app " + s.AppSlug + " (job)",
				"VpcId":            s.VpcID,
				"SecurityGroupEgress": []map[string]any{{
					"IpProtocol": "-1", "CidrIp": "0.0.0.0/0", "Description": "egress via NAT",
				}},
				"Tags": tags,
			},
		}
	}

	if s.HasDatabase && s.DbSgID != "" {
		resources["DbIngress"] = map[string]any{
			"Type": "AWS::EC2::SecurityGroupIngress",
			"Properties": map[string]any{
				"GroupId":               s.DbSgID,
				"IpProtocol":            "tcp",
				"FromPort":              5432,
				"ToPort":                5432,
				"SourceSecurityGroupId": ref("SecurityGroup", "GroupId"),
				"Description":           "from app " + s.AppSlug,
			},
		}
	}

	tmpl := map[string]any{
		"AWSTemplateFormatVersion": "2010-09-09",
		"Description":              fmt.Sprintf("%s app %s (managed by the %s control plane; do not edit by hand)", s.Platform, s.AppSlug, s.Platform),
		"Resources":                resources,
		"Outputs":                  outputs(s),
	}

	b, err := json.MarshalIndent(tmpl, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// BucketName is deterministic and globally unique: {platform}-app-{app}-{account},
// trimmed to S3's 63-character limit.
func BucketName(platform, app, account string) string {
	name := platform + "-app-" + app
	if max := 63 - len(account) - 1; len(name) > max {
		name = strings.TrimRight(name[:max], "-")
	}
	return name + "-" + account
}

// ruleActions is forward, optionally preceded by Google sign-in through the
// self-hosted Dex OIDC broker. The ALB handles the whole OAuth dance and
// passes the user's claims to the app in the x-amzn-oidc-data header. The
// client secret is a Secrets Manager dynamic reference, resolved by
// CloudFormation at deploy time, so it never lands in the template.
func ruleActions(s Spec) []map[string]any {
	forward := map[string]any{"Type": "forward", "TargetGroupArn": ref("TargetGroup", "")}
	if !s.RequireAuth {
		return []map[string]any{forward}
	}
	issuer := strings.TrimRight(s.OIDCIssuer, "/")
	forward["Order"] = 2
	return []map[string]any{{
		"Type":  "authenticate-oidc",
		"Order": 1,
		"AuthenticateOidcConfig": map[string]any{
			"Issuer":                   issuer,
			"AuthorizationEndpoint":    issuer + "/auth",
			"TokenEndpoint":            issuer + "/token",
			"UserInfoEndpoint":         issuer + "/userinfo",
			"ClientId":                 s.OIDCClientID,
			"ClientSecret":             "{{resolve:secretsmanager:" + s.OIDCClientSecretArn + ":SecretString}}",
			"OnUnauthenticatedRequest": "authenticate",
			"Scope":                    "openid email profile",
			"SessionCookieName":        "AppSignIn",
			"SessionTimeout":           28800,
		},
	}, forward}
}

// containers renders the app container plus the optional Redis sidecar.
func containers(s Spec, env, secrets []map[string]string, logGroupName string) []map[string]any {
	logConf := func(prefix string) map[string]any {
		return map[string]any{
			"LogDriver": "awslogs",
			"Options": map[string]string{
				"awslogs-group":         logGroupName,
				"awslogs-region":        s.Region,
				"awslogs-stream-prefix": prefix,
			},
		}
	}
	app := map[string]any{
		"Name":             "app",
		"Image":            s.ImageURI,
		"Essential":        true,
		"PortMappings":     []map[string]any{{"ContainerPort": s.Port, "Protocol": "tcp"}},
		"Environment":      env,
		"Secrets":          secrets,
		"LogConfiguration": logConf("app"),
		"LinuxParameters":  map[string]any{"InitProcessEnabled": true},
	}
	out := []map[string]any{app}
	if s.HasCache {
		app["DependsOn"] = []map[string]string{{"ContainerName": "redis", "Condition": "START"}}
		out = append(out, map[string]any{
			"Name": "redis",
			// ECR Public mirror of the official image: no Docker Hub pull limits.
			"Image":     "public.ecr.aws/docker/library/redis:7-alpine",
			"Essential": false,
			"Command":   []string{"redis-server", "--save", "", "--appendonly", "no", "--maxmemory", "200mb", "--maxmemory-policy", "allkeys-lru"},
			// Task-local only: no port mapping, so nothing outside the task can reach it.
			"MemoryReservation": 128,
			"LogConfiguration":  logConf("redis"),
		})
	}
	return out
}

// addJobs renders one scheduler role for the app and one schedule per job.
// The schedule starts a task from the app's current task definition with
// the app container's command replaced, in the app's own security group,
// on Spot like the service. The control plane watches the tasks and stops
// one that outlives the job's limit.
func addJobs(s Spec, resources map[string]any, roleName string, tags []map[string]string) {
	clusterArn := fmt.Sprintf("arn:aws:ecs:%s:%s:cluster/%s", s.Region, s.AccountID, s.ClusterName)
	resources["JobRole"] = map[string]any{
		"Type": "AWS::IAM::Role",
		"Properties": map[string]any{
			"RoleName": roleName + "-scheduler",
			"AssumeRolePolicyDocument": map[string]any{
				"Version": "2012-10-17",
				"Statement": []map[string]any{{
					"Effect":    "Allow",
					"Principal": map[string]any{"Service": "scheduler.amazonaws.com"},
					"Action":    "sts:AssumeRole",
					"Condition": map[string]any{"StringEquals": map[string]any{"aws:SourceAccount": s.AccountID}},
				}},
			},
			"Policies": []map[string]any{{
				"PolicyName": "run-app-task",
				"PolicyDocument": map[string]any{
					"Version": "2012-10-17",
					"Statement": []map[string]any{
						{
							"Effect":    "Allow",
							"Action":    []string{"ecs:RunTask"},
							"Resource":  fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s:*", s.Region, s.AccountID, roleName),
							"Condition": map[string]any{"ArnEquals": map[string]any{"ecs:cluster": clusterArn}},
						},
						{
							"Effect":    "Allow",
							"Action":    []string{"ecs:TagResource"},
							"Resource":  "*",
							"Condition": map[string]any{"StringEquals": map[string]any{"ecs:CreateAction": "RunTask"}},
						},
						{
							"Effect":   "Allow",
							"Action":   []string{"iam:PassRole"},
							"Resource": []any{ref("TaskRole", "Arn"), ref("ExecutionRole", "Arn")},
						},
					},
				},
			}},
			"Tags": tags,
		},
	}
	for _, j := range s.Jobs {
		target := map[string]any{}
		if len(j.Command) > 0 {
			input, _ := json.Marshal(map[string]any{
				"containerOverrides": []map[string]any{{"name": "app", "command": j.Command}},
			})
			target["Input"] = string(input)
		}
		state := "ENABLED"
		if !j.Enabled {
			state = "DISABLED"
		}
		resources["Job"+logicalID(j.Name)] = map[string]any{
			"Type": "AWS::Scheduler::Schedule",
			"Properties": map[string]any{
				"Name":                       roleName + "-" + j.Name,
				"Description":                fmt.Sprintf("%s job %q for app %s", s.Platform, j.Name, s.AppSlug),
				"ScheduleExpression":         j.Schedule,
				"ScheduleExpressionTimezone": "UTC",
				"FlexibleTimeWindow":         map[string]any{"Mode": "OFF"},
				"State":                      state,
				"Target": merge(target, map[string]any{
					"Arn":     clusterArn,
					"RoleArn": ref("JobRole", "Arn"),
					// A missed or failed start is not retried: the next
					// scheduled run is the retry, and the run list shows it.
					"RetryPolicy": map[string]any{"MaximumRetryAttempts": 0, "MaximumEventAgeInSeconds": 300},
					"EcsParameters": map[string]any{
						"TaskDefinitionArn":        ref("TaskDefinition", ""),
						"TaskCount":                1,
						"Group":                    JobGroup(j.Name),
						"CapacityProviderStrategy": []map[string]any{{"CapacityProvider": s.capacityProvider(), "Weight": 1}},
						"PlatformVersion":          "LATEST",
						"PropagateTags":            "TASK_DEFINITION",
						"NetworkConfiguration": map[string]any{
							"AwsvpcConfiguration": map[string]any{
								"AssignPublicIp": "DISABLED",
								"Subnets":        s.SubnetIDs,
								"SecurityGroups": []any{ref("SecurityGroup", "GroupId")},
							},
						},
					},
				}),
			},
		}
	}
}

// outputs: a job app has neither a target group nor an address.
func outputs(s Spec) map[string]any {
	out := map[string]any{"ServiceName": map[string]any{"Value": ref("Service", "Name")}}
	if !s.Headless {
		out["TargetGroupArn"] = map[string]any{"Value": ref("TargetGroup", "")}
		out["Url"] = map[string]any{"Value": "https://" + s.Hostname}
	}
	return out
}

func merge(into, from map[string]any) map[string]any {
	for k, v := range from {
		into[k] = v
	}
	return into
}

// logicalID turns "nightly-report" into "NightlyReport".
func logicalID(name string) string {
	var b strings.Builder
	upper := true
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
			if upper {
				r -= 'a' - 'A'
			}
			b.WriteRune(r)
			upper = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			upper = true
		default:
			upper = true
		}
	}
	return b.String()
}

// ref builds {"Ref": name} or {"Fn::GetAtt": [name, attr]}.
func ref(name, attr string) map[string]any {
	if attr == "" {
		return map[string]any{"Ref": name}
	}
	return map[string]any{"Fn::GetAtt": []string{name, attr}}
}

// Validate catches spec mistakes before they become CloudFormation errors.
func Validate(s Spec) error {
	var missing []string
	check := func(name, v string) {
		if strings.TrimSpace(v) == "" {
			missing = append(missing, name)
		}
	}
	check("AppName", s.AppSlug)
	check("Hostname", s.Hostname)
	check("Region", s.Region)
	check("AccountID", s.AccountID)
	check("VpcID", s.VpcID)
	check("SSMParamPrefix", s.SSMParamPrefix)
	if len(s.SubnetIDs) == 0 {
		missing = append(missing, "SubnetIDs")
	}
	if s.Runtime.OrDefault() == domain.RuntimeServerless {
		check("SitesBucket", s.Serverless.SitesBucket)
		check("ArtifactKey", s.Serverless.ArtifactKey)
		check("Adapter", s.Serverless.Adapter)
		if len(missing) > 0 {
			return fmt.Errorf("stack spec missing: %s", strings.Join(missing, ", "))
		}
		return nil
	}
	check("ImageURI", s.ImageURI)
	check("ClusterName", s.ClusterName)
	check("ListenerArn", s.ListenerArn)
	check("AlbSgID", s.AlbSgID)
	if s.RulePriority <= 1 {
		missing = append(missing, "RulePriority")
	}
	if len(missing) > 0 {
		return fmt.Errorf("stack spec missing: %s", strings.Join(missing, ", "))
	}
	if n := len(s.RuleHosts()); n > MaxRuleHosts {
		return fmt.Errorf("the load balancer matches at most %d hostnames per app; this app has %d (its platform address plus %d custom domains)", MaxRuleHosts, n, n-1)
	}
	return nil
}

// EnvPrefix is the upper-cased platform slug that prefixes the variables
// every container gets ({PREFIX}_APP, {PREFIX}_URL).
func (s Spec) EnvPrefix() string { return strings.ToUpper(s.Platform) }

func runtimeParamPrefix(s Spec) string {
	if s.RuntimeParamPrefix != "" {
		return s.RuntimeParamPrefix
	}
	return s.SSMParamPrefix
}
