package stacks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/assertions"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssns"
	"github.com/aws/jsii-runtime-go"
)

func TestJobUsageCaptureTemplate(t *testing.T) {
	app := awscdk.NewApp(&awscdk.AppProps{Outdir: jsii.String(t.TempDir())})
	stack := awscdk.NewStack(app, jsii.String("UsageTest"), &awscdk.StackProps{Env: &awscdk.Environment{Account: jsii.String("123456789012"), Region: jsii.String("us-east-1")}})
	topic := awssns.NewTopic(stack, jsii.String("Alerts"), nil)
	queue := newJobUsageQueue(stack, jsii.String("arn:aws:ecs:us-east-1:123456789012:cluster/test"), topic)
	role := awsiam.NewRole(stack, jsii.String("Consumer"), &awsiam.RoleProps{AssumedBy: awsiam.NewServicePrincipal(jsii.String("ecs-tasks.amazonaws.com"), nil)})
	queue.GrantConsumeMessages(role)
	template := assertions.Template_FromStack(stack, nil)
	template.ResourceCountIs(jsii.String("AWS::SQS::Queue"), jsii.Number(2))
	template.ResourceCountIs(jsii.String("AWS::Events::Archive"), jsii.Number(1))
	template.HasResourceProperties(jsii.String("AWS::SQS::Queue"), map[string]interface{}{"MessageRetentionPeriod": 1209600, "VisibilityTimeout": 300, "SqsManagedSseEnabled": true, "RedrivePolicy": map[string]interface{}{"maxReceiveCount": 8}})
	pattern := map[string]interface{}{"source": []string{"aws.ecs"}, "detail-type": []string{"ECS Task State Change"}, "account": []string{"123456789012"}, "region": []string{"us-east-1"}, "detail": map[string]interface{}{"clusterArn": []string{"arn:aws:ecs:us-east-1:123456789012:cluster/test"}, "lastStatus": []string{"STOPPED"}, "group": []interface{}{map[string]string{"prefix": "job:"}}}}
	template.HasResourceProperties(jsii.String("AWS::Events::Rule"), map[string]interface{}{"EventPattern": pattern, "Targets": assertions.Match_ArrayWith(&[]interface{}{assertions.Match_ObjectLike(&map[string]interface{}{"RetryPolicy": map[string]interface{}{"MaximumEventAgeInSeconds": 86400, "MaximumRetryAttempts": 185}, "DeadLetterConfig": assertions.Match_AnyValue()})})})
	template.HasResourceProperties(jsii.String("AWS::Events::Archive"), map[string]interface{}{"RetentionDays": 365, "EventPattern": pattern})
	resources := template.FindResources(jsii.String("AWS::SQS::Queue"), nil)
	for name, raw := range *resources {
		if (*raw)["DeletionPolicy"] != "Retain" {
			t.Errorf("queue %s can be deleted with evidence", name)
		}
	}
	// Inspect the whole generated policy: consumer permission must be scoped to
	// this queue, and EventBridge send permission must be conditioned on its rule.
	policies := template.FindResources(jsii.String("AWS::IAM::Policy"), nil)
	bytes, _ := json.Marshal(policies)
	if strings.Contains(string(bytes), "sqs:SendMessage") || strings.Contains(string(bytes), `"Resource":"*"`) {
		t.Fatal("consumer has write or wildcard queue access")
	}
	template.HasResourceProperties(jsii.String("AWS::SQS::QueuePolicy"), map[string]interface{}{"PolicyDocument": map[string]interface{}{"Statement": assertions.Match_ArrayWith(&[]interface{}{assertions.Match_ObjectLike(&map[string]interface{}{"Action": "sqs:SendMessage", "Principal": map[string]interface{}{"Service": "events.amazonaws.com"}, "Condition": map[string]interface{}{"ArnEquals": map[string]interface{}{"aws:SourceArn": assertions.Match_AnyValue()}}})})}})
	template.ResourceCountIs(jsii.String("AWS::CloudWatch::Alarm"), jsii.Number(2))
	for name, raw := range *template.FindResources(jsii.String("AWS::CloudWatch::Alarm"), nil) {
		props := (*raw)["Properties"].(map[string]interface{})
		if len(props["AlarmActions"].([]interface{})) != 1 {
			t.Errorf("alarm %s has no notification action", name)
		}
	}
}
