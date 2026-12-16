package awsx

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

// TaskInfo is one ECS task as the scheduled-job watcher sees it.
type TaskInfo struct {
	CPU           int
	ARN           string
	Family        string // task definition family, e.g. {platform}-app-echo
	Group         string // "service:{platform}-app-echo" or "job:nightly"
	LastStatus    string // PROVISIONING, RUNNING, STOPPED, ...
	StoppedReason string
	CreatedAt     time.Time
	StartedAt     time.Time
	StoppedAt     time.Time
	ExitCode      *int // the "app" container's, once it has exited
}

// Tasks starts, lists and stops one-off tasks for scheduled jobs.
type Tasks interface {
	// ListTasks lists the cluster's tasks by desired status: running, or
	// stopped (ECS keeps stopped tasks visible for about an hour).
	ListTasks(ctx context.Context, cluster string, stopped bool) ([]TaskInfo, error)
	// RunTask starts one task from the family's latest task definition with
	// the service's network settings and capacity, overriding the app
	// container's command. Returns the task ARN.
	RunTask(ctx context.Context, cluster, service, family, group string, command []string) (string, error)
	StopTask(ctx context.Context, cluster, arn, reason string) error
}

type taskClient struct{ c *ecs.Client }

func (t *taskClient) ListTasks(ctx context.Context, cluster string, stopped bool) ([]TaskInfo, error) {
	status := ecstypes.DesiredStatusRunning
	if stopped {
		status = ecstypes.DesiredStatusStopped
	}
	var arns []string
	var token *string
	for {
		out, err := t.c.ListTasks(ctx, &ecs.ListTasksInput{Cluster: aws.String(cluster), DesiredStatus: status, NextToken: token})
		if err != nil {
			return nil, err
		}
		arns = append(arns, out.TaskArns...)
		if out.NextToken == nil {
			break
		}
		token = out.NextToken
	}
	res := []TaskInfo{}
	for i := 0; i < len(arns); i += 100 {
		end := min(i+100, len(arns))
		out, err := t.c.DescribeTasks(ctx, &ecs.DescribeTasksInput{Cluster: aws.String(cluster), Tasks: arns[i:end]})
		if err != nil {
			return nil, err
		}
		for _, task := range out.Tasks {
			info := TaskInfo{
				ARN:           aws.ToString(task.TaskArn),
				Family:        familyOf(aws.ToString(task.TaskDefinitionArn)),
				Group:         aws.ToString(task.Group),
				LastStatus:    aws.ToString(task.LastStatus),
				StoppedReason: aws.ToString(task.StoppedReason),
				CreatedAt:     aws.ToTime(task.CreatedAt),
				StartedAt:     aws.ToTime(task.StartedAt),
				StoppedAt:     aws.ToTime(task.StoppedAt),
			}
			info.CPU, _ = strconv.Atoi(aws.ToString(task.Cpu))
			for _, c := range task.Containers {
				if aws.ToString(c.Name) == "app" && c.ExitCode != nil {
					code := int(*c.ExitCode)
					info.ExitCode = &code
				}
			}
			res = append(res, info)
		}
	}
	return res, nil
}

func (t *taskClient) RunTask(ctx context.Context, cluster, service, family, group string, command []string) (string, error) {
	svc, err := t.c.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String(cluster), Services: []string{service}})
	if err != nil {
		return "", err
	}
	if len(svc.Services) == 0 || svc.Services[0].NetworkConfiguration == nil {
		return "", errors.New("the app's service is not running yet")
	}
	s := svc.Services[0]
	in := &ecs.RunTaskInput{
		Cluster:              aws.String(cluster),
		TaskDefinition:       aws.String(family), // latest ACTIVE revision
		Count:                aws.Int32(1),
		Group:                aws.String(group),
		StartedBy:            aws.String("control-plane"),
		NetworkConfiguration: s.NetworkConfiguration,
		EnableECSManagedTags: true,
		PropagateTags:        ecstypes.PropagateTagsTaskDefinition,
		Overrides: &ecstypes.TaskOverride{
			ContainerOverrides: []ecstypes.ContainerOverride{{Name: aws.String("app"), Command: command}},
		},
	}
	if len(s.CapacityProviderStrategy) > 0 {
		in.CapacityProviderStrategy = s.CapacityProviderStrategy
	} else {
		in.LaunchType = ecstypes.LaunchTypeFargate
	}
	out, err := t.c.RunTask(ctx, in)
	if err != nil {
		return "", err
	}
	if len(out.Failures) > 0 {
		return "", errors.New("could not start the task: " + aws.ToString(out.Failures[0].Reason))
	}
	if len(out.Tasks) == 0 {
		return "", errors.New("could not start the task")
	}
	return aws.ToString(out.Tasks[0].TaskArn), nil
}

func (t *taskClient) StopTask(ctx context.Context, cluster, arn, reason string) error {
	_, err := t.c.StopTask(ctx, &ecs.StopTaskInput{Cluster: aws.String(cluster), Task: aws.String(arn), Reason: aws.String(reason)})
	return err
}

// familyOf extracts "{platform}-app-echo" from ".../task-definition/{platform}-app-echo:12".
func familyOf(taskDefArn string) string {
	s := taskDefArn
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, ":"); i >= 0 {
		s = s[:i]
	}
	return s
}
