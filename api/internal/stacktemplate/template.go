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
)

// Spec is everything the template needs. The control plane fills it from the
// app record plus the platform configuration it was booted with.
type Spec struct {
	Platform string // "runway"
	Stage    string // "sandbox"
	AppName  string
	Hostname string // {app}.{baseDomain}
	ImageURI string // {registry}/{platform}/{app}@sha256:...

	Port       int
	HealthPath string
	CPU        int
	MemoryMB   int
	Replicas   int

	// Platform wiring.
	Region          string
	AccountID       string
	VpcID           string
	SubnetIDs       []string
	ClusterName     string
	ListenerArn     string
	AlbSgID         string
	DbSgID          string // ingress added only when HasDatabase
	HasDatabase     bool
	RulePriority    int
	SSMParamPrefix  string   // /runway/sandbox/apps/{app}
	SecretKeys      []string // env var names, one SSM SecureString each
	LogRetentionDay int
}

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
	keys := append([]string(nil), s.SecretKeys...)
	sort.Strings(keys)

	tags := []map[string]string{
		{"Key": "platform", "Value": s.Platform},
		{"Key": "stage", "Value": s.Stage},
		{"Key": "app", "Value": s.AppName},
	}

	paramArn := func(key string) string {
		return fmt.Sprintf("arn:aws:ssm:%s:%s:parameter%s/%s", s.Region, s.AccountID, s.SSMParamPrefix, key)
	}

	secrets := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		secrets = append(secrets, map[string]string{"Name": k, "ValueFrom": paramArn(k)})
	}

	logGroupName := "/ecs/" + s.Platform + "/" + s.AppName
	roleName := s.Platform + "-app-" + s.AppName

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
				"GroupDescription": s.Platform + " app " + s.AppName,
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
				"ContainerDefinitions": []map[string]any{{
					"Name":      "app",
					"Image":     s.ImageURI,
					"Essential": true,
					"PortMappings": []map[string]any{{
						"ContainerPort": s.Port, "Protocol": "tcp",
					}},
					"Environment": []map[string]string{
						{"Name": "PORT", "Value": fmt.Sprint(s.Port)},
						{"Name": "RUNWAY_APP", "Value": s.AppName},
						{"Name": "RUNWAY_URL", "Value": "https://" + s.Hostname},
						{"Name": "NODE_ENV", "Value": "production"},
					},
					"Secrets": secrets,
					"LogConfiguration": map[string]any{
						"LogDriver": "awslogs",
						"Options": map[string]string{
							"awslogs-group":         logGroupName,
							"awslogs-region":        s.Region,
							"awslogs-stream-prefix": "app",
						},
					},
					"LinuxParameters": map[string]any{"InitProcessEnabled": true},
				}},
				"Tags": tags,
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
					"HostHeaderConfig": map[string]any{"Values": []string{s.Hostname}},
				}},
				"Actions": []map[string]any{{
					"Type":           "forward",
					"TargetGroupArn": ref("TargetGroup", ""),
				}},
			},
		},
		"Service": map[string]any{
			"Type":      "AWS::ECS::Service",
			"DependsOn": []string{"ListenerRule"},
			"Properties": map[string]any{
				"ServiceName":    roleName,
				"Cluster":        s.ClusterName,
				"LaunchType":     "FARGATE",
				"TaskDefinition": ref("TaskDefinition", ""),
				"DesiredCount":   s.Replicas,
				"DeploymentConfiguration": map[string]any{
					"MinimumHealthyPercent":    0,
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

	if s.HasDatabase && s.DbSgID != "" {
		resources["DbIngress"] = map[string]any{
			"Type": "AWS::EC2::SecurityGroupIngress",
			"Properties": map[string]any{
				"GroupId":               s.DbSgID,
				"IpProtocol":            "tcp",
				"FromPort":              5432,
				"ToPort":                5432,
				"SourceSecurityGroupId": ref("SecurityGroup", "GroupId"),
				"Description":           "from app " + s.AppName,
			},
		}
	}

	tmpl := map[string]any{
		"AWSTemplateFormatVersion": "2010-09-09",
		"Description":              fmt.Sprintf("%s app %s (managed by the %s control plane; do not edit by hand)", s.Platform, s.AppName, s.Platform),
		"Resources":                resources,
		"Outputs": map[string]any{
			"ServiceName":    map[string]any{"Value": ref("Service", "Name")},
			"TargetGroupArn": map[string]any{"Value": ref("TargetGroup", "")},
			"Url":            map[string]any{"Value": "https://" + s.Hostname},
		},
	}

	b, err := json.MarshalIndent(tmpl, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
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
	check("AppName", s.AppName)
	check("Hostname", s.Hostname)
	check("ImageURI", s.ImageURI)
	check("Region", s.Region)
	check("AccountID", s.AccountID)
	check("VpcID", s.VpcID)
	check("ClusterName", s.ClusterName)
	check("ListenerArn", s.ListenerArn)
	check("AlbSgID", s.AlbSgID)
	check("SSMParamPrefix", s.SSMParamPrefix)
	if len(s.SubnetIDs) == 0 {
		missing = append(missing, "SubnetIDs")
	}
	if s.RulePriority <= 1 {
		missing = append(missing, "RulePriority")
	}
	if len(missing) > 0 {
		return fmt.Errorf("stack spec missing: %s", strings.Join(missing, ", "))
	}
	return nil
}
