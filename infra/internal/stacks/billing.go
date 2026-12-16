package stacks

import (
	"airstrip/infra/internal/config"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsbudgets"
	"github.com/aws/aws-cdk-go/awscdk/v2/awsiam"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssns"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssnssubscriptions"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type BillingStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
	// MonthlyUSD is the budget line. Per-app ceilings bound what one app can
	// cost; this bounds how many apps can appear before someone is told.
	MonthlyUSD float64
	// Emails receive every alert. Each address gets a confirmation mail from
	// SNS on first deploy and is silent until it is clicked.
	Emails []string
}

type BillingStack struct {
	awscdk.Stack
	Topic awssns.Topic
}

// NewBillingStack is the account's one cost alarm: a monthly budget that
// notifies an SNS topic at 50% and 80% of the line, when the month's
// forecast crosses it, and when actual spend does. Budgets is a global
// service; the stack lives in the platform region like everything else.
func NewBillingStack(scope constructs.Construct, id string, props *BillingStackProps) *BillingStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	name := props.Core.AppName + "-" + props.Core.Stage

	topic := awssns.NewTopic(stack, jsii.String("Alerts"), &awssns.TopicProps{
		TopicName:   jsii.String(name + "-billing"),
		DisplayName: jsii.String(props.Core.ProductName + " " + props.Core.Stage + " billing"),
	})
	topic.AddToResourcePolicy(awsiam.NewPolicyStatement(&awsiam.PolicyStatementProps{
		Principals: &[]awsiam.IPrincipal{awsiam.NewServicePrincipal(jsii.String("budgets.amazonaws.com"), nil)},
		Actions:    jsii.Strings("sns:Publish"),
		Resources:  jsii.Strings(*topic.TopicArn()),
	}))
	for _, email := range props.Emails {
		topic.AddSubscription(awssnssubscriptions.NewEmailSubscription(jsii.String(email), nil))
	}

	subscribers := &[]*awsbudgets.CfnBudget_SubscriberProperty{{
		SubscriptionType: jsii.String("SNS"),
		Address:          topic.TopicArn(),
	}}
	notify := func(kind string, threshold float64) *awsbudgets.CfnBudget_NotificationWithSubscribersProperty {
		return &awsbudgets.CfnBudget_NotificationWithSubscribersProperty{
			Notification: &awsbudgets.CfnBudget_NotificationProperty{
				NotificationType:   jsii.String(kind),
				ComparisonOperator: jsii.String("GREATER_THAN"),
				Threshold:          jsii.Number(threshold),
				ThresholdType:      jsii.String("PERCENTAGE"),
			},
			Subscribers: subscribers,
		}
	}

	awsbudgets.NewCfnBudget(stack, jsii.String("Monthly"), &awsbudgets.CfnBudgetProps{
		Budget: &awsbudgets.CfnBudget_BudgetDataProperty{
			BudgetName:  jsii.String(name + "-monthly"),
			BudgetType:  jsii.String("COST"),
			TimeUnit:    jsii.String("MONTHLY"),
			BudgetLimit: &awsbudgets.CfnBudget_SpendProperty{Amount: jsii.Number(props.MonthlyUSD), Unit: jsii.String("USD")},
		},
		NotificationsWithSubscribers: &[]*awsbudgets.CfnBudget_NotificationWithSubscribersProperty{
			notify("ACTUAL", 50),
			notify("ACTUAL", 80),
			notify("FORECASTED", 100),
			notify("ACTUAL", 100),
		},
	})

	awscdk.NewCfnOutput(stack, jsii.String("BillingTopicArn"), &awscdk.CfnOutputProps{
		Value:       topic.TopicArn(),
		Description: jsii.String("Budget alerts land here; subscribe more addresses or a Chatbot channel to it"),
	})

	return &BillingStack{Stack: stack, Topic: topic}
}
