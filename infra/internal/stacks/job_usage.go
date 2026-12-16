package stacks

import (
	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscloudwatch"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscloudwatchactions"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsevents"
	"github.com/aws/aws-cdk-go/awscdk/v2/awseventstargets"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssns"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssqs"
	"github.com/aws/jsii-runtime-go"
)

// Capture while the control plane is down. Queue retention covers ordinary
// outages; the archive supports operator replay beyond queue retention.
func newJobUsageQueue(stack awscdk.Stack, clusterARN *string, alerts awssns.ITopic) awssqs.Queue {
	dead := awssqs.NewQueue(stack, jsii.String("JobUsageDeadLetters"), &awssqs.QueueProps{
		Encryption: awssqs.QueueEncryption_SQS_MANAGED, EnforceSSL: jsii.Bool(true),
		RetentionPeriod: awscdk.Duration_Days(jsii.Number(14)), RemovalPolicy: awscdk.RemovalPolicy_RETAIN,
	})
	queue := awssqs.NewQueue(stack, jsii.String("JobUsageQueue"), &awssqs.QueueProps{
		Encryption: awssqs.QueueEncryption_SQS_MANAGED, EnforceSSL: jsii.Bool(true),
		RetentionPeriod: awscdk.Duration_Days(jsii.Number(14)), RemovalPolicy: awscdk.RemovalPolicy_RETAIN,
		VisibilityTimeout: awscdk.Duration_Minutes(jsii.Number(5)), ReceiveMessageWaitTime: awscdk.Duration_Seconds(jsii.Number(20)),
		DeadLetterQueue: &awssqs.DeadLetterQueue{Queue: dead, MaxReceiveCount: jsii.Number(8)},
	})
	pattern := &awsevents.EventPattern{
		Source: jsii.Strings("aws.ecs"), DetailType: jsii.Strings("ECS Task State Change"),
		Account: jsii.Strings(*stack.Account()), Region: jsii.Strings(*stack.Region()),
		Detail: &map[string]interface{}{"clusterArn": []*string{clusterARN}, "lastStatus": []string{"STOPPED"}, "group": []interface{}{map[string]string{"prefix": "job:"}}},
	}
	bus := awsevents.EventBus_FromEventBusName(stack, jsii.String("JobUsageBus"), jsii.String("default"))
	rule := awsevents.NewRule(stack, jsii.String("JobUsageRule"), &awsevents.RuleProps{EventBus: bus, EventPattern: pattern})
	rule.AddTarget(awseventstargets.NewSqsQueue(queue, &awseventstargets.SqsQueueProps{DeadLetterQueue: dead, MaxEventAge: awscdk.Duration_Hours(jsii.Number(24)), RetryAttempts: jsii.Number(185)}))
	archive := awsevents.NewArchive(stack, jsii.String("JobUsageArchive"), &awsevents.ArchiveProps{SourceEventBus: bus, EventPattern: pattern, Retention: awscdk.Duration_Days(jsii.Number(365))})
	archive.ApplyRemovalPolicy(awscdk.RemovalPolicy_RETAIN)
	// Alarm actions are wired to the existing billing notification topic by main.
	backlog := awscloudwatch.NewAlarm(stack, jsii.String("JobUsageBacklog"), &awscloudwatch.AlarmProps{
		Metric:    queue.MetricApproximateAgeOfOldestMessage(&awscloudwatch.MetricOptions{Period: awscdk.Duration_Minutes(jsii.Number(5)), Statistic: jsii.String("Maximum")}),
		Threshold: jsii.Number(3600), EvaluationPeriods: jsii.Number(1), ComparisonOperator: awscloudwatch.ComparisonOperator_GREATER_THAN_OR_EQUAL_TO_THRESHOLD, TreatMissingData: awscloudwatch.TreatMissingData_NOT_BREACHING,
	})
	failed := awscloudwatch.NewAlarm(stack, jsii.String("JobUsageDeadLettersAlarm"), &awscloudwatch.AlarmProps{
		Metric:    dead.MetricApproximateNumberOfMessagesVisible(&awscloudwatch.MetricOptions{Period: awscdk.Duration_Minutes(jsii.Number(5)), Statistic: jsii.String("Maximum")}),
		Threshold: jsii.Number(1), EvaluationPeriods: jsii.Number(1), ComparisonOperator: awscloudwatch.ComparisonOperator_GREATER_THAN_OR_EQUAL_TO_THRESHOLD, TreatMissingData: awscloudwatch.TreatMissingData_NOT_BREACHING,
	})
	if alerts != nil {
		action := awscloudwatchactions.NewSnsAction(alerts)
		backlog.AddAlarmAction(action)
		failed.AddAlarmAction(action)
	}
	awscdk.NewCfnOutput(stack, jsii.String("JobUsageQueueURL"), &awscdk.CfnOutputProps{Value: queue.QueueUrl()})
	awscdk.NewCfnOutput(stack, jsii.String("JobUsageDeadLetterQueueURL"), &awscdk.CfnOutputProps{Value: dead.QueueUrl()})
	awscdk.NewCfnOutput(stack, jsii.String("JobUsageArchiveName"), &awscdk.CfnOutputProps{Value: archive.ArchiveName()})
	awscdk.NewCfnOutput(stack, jsii.String("JobUsageRuleARN"), &awscdk.CfnOutputProps{Value: rule.RuleArn()})
	return queue
}
