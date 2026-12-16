package awsx

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

// RolloutState is where an ECS service's newest deployment stands.
type RolloutState struct {
	// Status is "in-progress", "completed" or "failed" (the circuit breaker
	// rolled it back).
	TaskDefinition string
	Status         string
	Reason         string
	Running        int
	Desired        int
}

// Services changes a container app's image without CloudFormation: a new
// task definition revision with the image swapped, then an UpdateService.
// The app's stack keeps owning the shape; CloudFormation re-renders from
// the app record on the next shape change, so the two never disagree.
type Services interface {
	// TaskDefinition is the ARN of the revision the service runs now.
	TaskDefinition(ctx context.Context, cluster, service string) (string, error)
	// RegisterWithImage copies a task definition revision with the "app"
	// container's image replaced and returns the new revision's ARN.
	RegisterWithImage(ctx context.Context, taskDefArn, image, runtimePrefix string) (string, error)
	// Update points the service at a task definition and starts a rollout.
	// With force set (same revision) ECS starts a fresh deployment anyway,
	// which is how changed secrets are picked up.
	Update(ctx context.Context, cluster, service, taskDefArn string, force bool) error
	// Rollout reports the newest deployment's state.
	Rollout(ctx context.Context, cluster, service string) (RolloutState, error)
}

type serviceClient struct{ c *ecs.Client }

func (s *serviceClient) TaskDefinition(ctx context.Context, cluster, service string) (string, error) {
	out, err := s.c.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String(cluster), Services: []string{service}})
	if err != nil {
		return "", err
	}
	if len(out.Services) == 0 || aws.ToString(out.Services[0].Status) == "INACTIVE" {
		return "", ErrNotFound
	}
	return aws.ToString(out.Services[0].TaskDefinition), nil
}

func (s *serviceClient) RegisterWithImage(ctx context.Context, taskDefArn, image, runtimePrefix string) (string, error) {
	cur, err := s.c.DescribeTaskDefinition(ctx, &ecs.DescribeTaskDefinitionInput{TaskDefinition: aws.String(taskDefArn), Include: []ecstypes.TaskDefinitionField{ecstypes.TaskDefinitionFieldTags}})
	if err != nil {
		return "", err
	}
	td := cur.TaskDefinition
	if td == nil {
		return "", errors.New("task definition not found")
	}
	found := false
	for i := range td.ContainerDefinitions {
		if aws.ToString(td.ContainerDefinitions[i].Name) == "app" {
			td.ContainerDefinitions[i].Image = aws.String(image)
			if runtimePrefix != "" {
				for j, secret := range td.ContainerDefinitions[i].Secrets {
					arn := aws.ToString(secret.ValueFrom)
					if n := strings.Index(arn, ":parameter/"); n >= 0 {
						td.ContainerDefinitions[i].Secrets[j].ValueFrom = aws.String(arn[:n] + ":parameter" + runtimePrefix + "/" + aws.ToString(secret.Name))
					}
				}
			}
			found = true
		}
	}
	if !found {
		return "", errors.New("the task definition has no app container")
	}
	in := &ecs.RegisterTaskDefinitionInput{
		Family:                  td.Family,
		ContainerDefinitions:    td.ContainerDefinitions,
		Cpu:                     td.Cpu,
		Memory:                  td.Memory,
		NetworkMode:             td.NetworkMode,
		RequiresCompatibilities: td.RequiresCompatibilities,
		RuntimePlatform:         td.RuntimePlatform,
		ExecutionRoleArn:        td.ExecutionRoleArn,
		TaskRoleArn:             td.TaskRoleArn,
		Volumes:                 td.Volumes,
		EphemeralStorage:        td.EphemeralStorage,
		Tags:                    cur.Tags,
	}
	out, err := s.c.RegisterTaskDefinition(ctx, in)
	if err != nil {
		return "", err
	}
	return aws.ToString(out.TaskDefinition.TaskDefinitionArn), nil
}

func (s *serviceClient) Update(ctx context.Context, cluster, service, taskDefArn string, force bool) error {
	_, err := s.c.UpdateService(ctx, &ecs.UpdateServiceInput{Cluster: aws.String(cluster), Service: aws.String(service), TaskDefinition: aws.String(taskDefArn), ForceNewDeployment: force})
	return err
}

func (s *serviceClient) Rollout(ctx context.Context, cluster, service string) (RolloutState, error) {
	out, err := s.c.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String(cluster), Services: []string{service}})
	if err != nil {
		return RolloutState{}, err
	}
	if len(out.Services) == 0 {
		return RolloutState{}, ErrNotFound
	}
	svc := out.Services[0]
	st := RolloutState{Status: "in-progress", Desired: int(svc.DesiredCount), Running: int(svc.RunningCount)}
	for _, d := range svc.Deployments {
		if aws.ToString(d.Status) != "PRIMARY" {
			continue
		}
		switch d.RolloutState {
		case ecstypes.DeploymentRolloutStateCompleted:
			st.Status = "completed"
		case ecstypes.DeploymentRolloutStateFailed:
			st.Status = "failed"
			st.Reason = aws.ToString(d.RolloutStateReason)
		}
		st.TaskDefinition = aws.ToString(d.TaskDefinition)
		st.Running, st.Desired = int(d.RunningCount), int(d.DesiredCount)
	}
	// A rolled-back deployment leaves the previous revision PRIMARY again
	// with a reason on the service events; surface the breaker's words.
	if st.Status == "failed" && st.Reason == "" && len(svc.Events) > 0 {
		st.Reason = aws.ToString(svc.Events[0].Message)
	}
	if strings.Contains(st.Reason, "circuit breaker") {
		st.Reason = "ECS Deployment Circuit Breaker was triggered"
	}
	return st, nil
}
