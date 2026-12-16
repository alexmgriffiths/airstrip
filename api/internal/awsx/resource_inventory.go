package awsx

import (
	"context"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"time"
)

type ManagedStack struct {
	Name      string
	CreatedAt time.Time
	Tags      map[string]string
}

func (s *stackClient) Template(ctx context.Context, name string) (string, error) {
	out, err := s.c.GetTemplate(ctx, &cloudformation.GetTemplateInput{StackName: aws.String(name)})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.TemplateBody), nil
}
func (s *stackClient) ManagedStacks(ctx context.Context, platform, stage string) ([]ManagedStack, error) {
	pager := cloudformation.NewDescribeStacksPaginator(s.c, &cloudformation.DescribeStacksInput{})
	var result []ManagedStack
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, st := range page.Stacks {
			tags := map[string]string{}
			for _, tag := range st.Tags {
				tags[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
			}
			if tags["platform"] != platform || tags["stage"] != stage {
				continue
			}
			result = append(result, ManagedStack{Name: aws.ToString(st.StackName), CreatedAt: aws.ToTime(st.CreationTime), Tags: tags})
		}
	}
	return result, nil
}
