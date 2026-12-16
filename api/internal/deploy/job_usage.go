package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
)

type jobUsageStore interface {
	ObserveJobUsage(context.Context, string, domain.JobUsage) error
}

// This is a private queue consumer, never an HTTP endpoint. The queue grants
// SendMessage only to our EventBridge rule. Defense in depth checks the envelope
// and ARNs again before any customer usage is recorded.
func (s *Service) consumeJobUsage(ctx context.Context, message awsx.UsageMessage) error {
	var event struct {
		Source     string `json:"source"`
		DetailType string `json:"detail-type"`
		Account    string `json:"account"`
		Region     string `json:"region"`
		Detail     struct {
			ClusterARN        string    `json:"clusterArn"`
			TaskARN           string    `json:"taskArn"`
			TaskDefinitionARN string    `json:"taskDefinitionArn"`
			Group             string    `json:"group"`
			Status            string    `json:"lastStatus"`
			CPU               string    `json:"cpu"`
			CreatedAt         time.Time `json:"createdAt"`
			StartedAt         time.Time `json:"startedAt"`
			StoppedAt         time.Time `json:"stoppedAt"`
		} `json:"detail"`
	}
	if err := json.Unmarshal([]byte(message.Body), &event); err != nil {
		return fmt.Errorf("invalid job usage event")
	}
	d := event.Detail
	if event.Source != "aws.ecs" || event.DetailType != "ECS Task State Change" || event.Account != s.cfg.AWSAccountID || event.Region != s.cfg.AWSRegion || d.ClusterARN != s.cfg.ECSClusterARN || d.Status != "STOPPED" || !strings.HasPrefix(d.Group, "job:") || len(d.Group) == 4 {
		return fmt.Errorf("unexpected job usage event origin or task kind")
	}
	cluster, err := arn.Parse(d.ClusterARN)
	if err != nil {
		return fmt.Errorf("invalid cluster ARN")
	}
	task, err := arn.Parse(d.TaskARN)
	if err != nil {
		return fmt.Errorf("invalid task ARN")
	}
	definition, err := arn.Parse(d.TaskDefinitionARN)
	if err != nil {
		return fmt.Errorf("invalid task definition ARN")
	}
	for _, a := range []arn.ARN{cluster, task, definition} {
		if a.Service != "ecs" || a.AccountID != event.Account || a.Region != event.Region || a.Partition != cluster.Partition {
			return fmt.Errorf("job usage ARN origin mismatch")
		}
	}
	clusterName, ok := strings.CutPrefix(cluster.Resource, "cluster/")
	if !ok || clusterName == "" || !strings.HasPrefix(task.Resource, "task/"+clusterName+"/") {
		return fmt.Errorf("job usage task cluster mismatch")
	}
	familyRevision, ok := strings.CutPrefix(definition.Resource, "task-definition/"+s.cfg.PlatformName+"-app-")
	if !ok {
		return fmt.Errorf("job usage task family mismatch")
	}
	slug, revision, ok := strings.Cut(familyRevision, ":")
	n, err := strconv.Atoi(revision)
	if !ok || slug == "" || err != nil || n < 1 {
		return fmt.Errorf("invalid job usage task revision")
	}
	cpu, err := strconv.Atoi(d.CPU)
	if err != nil {
		return fmt.Errorf("invalid job usage CPU")
	}
	st, ok := s.store.(jobUsageStore)
	if !ok {
		return fmt.Errorf("job usage persistence unavailable")
	}
	return st.ObserveJobUsage(ctx, slug, domain.JobUsage{TaskARN: d.TaskARN, CPU: cpu, CreatedAt: d.CreatedAt, StartedAt: d.StartedAt, StoppedAt: d.StoppedAt})
}

func (s *Service) collectJobUsage(ctx context.Context) error {
	messages, err := s.aws.UsageQueue.Receive(ctx, s.cfg.JobUsageQueueURL)
	if err != nil {
		return err
	}
	for _, message := range messages {
		// A poison event must not prevent processing the rest of this batch. Failed
		// writes are never acknowledged; SQS retries and eventually isolates them.
		if err := s.consumeJobUsage(ctx, message); err != nil {
			s.log.Error("record job usage; message retained for retry", "err", err)
			continue
		}
		if err := s.aws.UsageQueue.Delete(ctx, s.cfg.JobUsageQueueURL, message.Receipt); err != nil {
			s.log.Error("acknowledge job usage", "err", err)
		}
	}
	return nil
}

func (s *Service) RunJobUsage(ctx context.Context) {
	if s.cfg.JobUsageQueueURL == "" || s.aws == nil || s.aws.UsageQueue == nil {
		return
	}
	for ctx.Err() == nil {
		if err := s.collectJobUsage(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("receive job usage", "err", err)
			timer := time.NewTimer(5 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}
