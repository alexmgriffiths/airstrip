package awsx

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
)

// TargetHealth is what the load balancer currently sees behind one target
// group: counts per state, plus the reason for the first unhealthy target.
type TargetHealth struct {
	Healthy, Unhealthy, Initial int
	Reason                      string // e.g. "Target.ResponseCodeMismatch", "Target.Timeout"
	Description                 string // e.g. "Health checks failed with these codes: [404]"
}

type Targets interface {
	Health(ctx context.Context, targetGroupArn string) (TargetHealth, error)
}

type targetClient struct{ c *elbv2.Client }

func (t *targetClient) Health(ctx context.Context, targetGroupArn string) (TargetHealth, error) {
	out, err := t.c.DescribeTargetHealth(ctx, &elbv2.DescribeTargetHealthInput{TargetGroupArn: aws.String(targetGroupArn)})
	if err != nil {
		return TargetHealth{}, err
	}
	var th TargetHealth
	for _, d := range out.TargetHealthDescriptions {
		if d.TargetHealth == nil {
			continue
		}
		switch string(d.TargetHealth.State) {
		case "healthy":
			th.Healthy++
		case "unhealthy":
			th.Unhealthy++
			if th.Reason == "" {
				th.Reason = string(d.TargetHealth.Reason)
				th.Description = aws.ToString(d.TargetHealth.Description)
			}
		case "initial":
			th.Initial++
		}
	}
	return th, nil
}
