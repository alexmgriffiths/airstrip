package awsx

import (
	"context"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type UsageMessage struct{ Body, Receipt string }
type UsageQueue interface {
	Receive(context.Context, string) ([]UsageMessage, error)
	Delete(context.Context, string, string) error
}
type usageQueueClient struct{ c *sqs.Client }

func (q *usageQueueClient) Receive(ctx context.Context, url string) ([]UsageMessage, error) {
	out, err := q.c.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{QueueUrl: aws.String(url), MaxNumberOfMessages: 10, WaitTimeSeconds: 20, VisibilityTimeout: 300})
	if err != nil {
		return nil, err
	}
	messages := make([]UsageMessage, 0, len(out.Messages))
	for _, m := range out.Messages {
		messages = append(messages, UsageMessage{Body: aws.ToString(m.Body), Receipt: aws.ToString(m.ReceiptHandle)})
	}
	return messages, nil
}
func (q *usageQueueClient) Delete(ctx context.Context, url, receipt string) error {
	_, err := q.c.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: aws.String(url), ReceiptHandle: aws.String(receipt)})
	return err
}
