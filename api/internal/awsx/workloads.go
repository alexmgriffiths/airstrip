package awsx

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	st "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
)

type Workloads interface {
	SetReplicas(context.Context, string, string, int) error
	SetConcurrency(context.Context, string, int) error
	SetSchedule(context.Context, string, bool) error
}
type workloadClient struct {
	ecs       *ecs.Client
	lambda    *lambda.Client
	scheduler *scheduler.Client
}

func (w *workloadClient) SetReplicas(ctx context.Context, cluster, service string, n int) error {
	_, err := w.ecs.UpdateService(ctx, &ecs.UpdateServiceInput{Cluster: aws.String(cluster), Service: aws.String(service), DesiredCount: aws.Int32(int32(n))})
	var missing *ecstypes.ServiceNotFoundException
	if n == 0 && errors.As(err, &missing) {
		return nil
	}
	return err
}
func (w *workloadClient) SetConcurrency(ctx context.Context, name string, n int) error {
	var err error
	if n < 0 {
		_, err = w.lambda.DeleteFunctionConcurrency(ctx, &lambda.DeleteFunctionConcurrencyInput{FunctionName: aws.String(name)})
	} else {
		_, err = w.lambda.PutFunctionConcurrency(ctx, &lambda.PutFunctionConcurrencyInput{FunctionName: aws.String(name), ReservedConcurrentExecutions: aws.Int32(int32(n))})
	}
	if isMissingFunctionError(err) {
		return nil
	}
	return err
}
func (w *workloadClient) SetSchedule(ctx context.Context, name string, enabled bool) error {
	cur, err := w.scheduler.GetSchedule(ctx, &scheduler.GetScheduleInput{Name: aws.String(name)})
	var nf *st.ResourceNotFoundException
	if errors.As(err, &nf) {
		return nil
	}
	if err != nil {
		return err
	}
	state := st.ScheduleStateDisabled
	if enabled {
		state = st.ScheduleStateEnabled
	}
	if cur.State == state {
		return nil
	}
	_, err = w.scheduler.UpdateSchedule(ctx, &scheduler.UpdateScheduleInput{Name: cur.Name, GroupName: cur.GroupName, ScheduleExpression: cur.ScheduleExpression, ScheduleExpressionTimezone: cur.ScheduleExpressionTimezone, StartDate: cur.StartDate, EndDate: cur.EndDate, Description: cur.Description, FlexibleTimeWindow: cur.FlexibleTimeWindow, Target: cur.Target, State: state, KmsKeyArn: cur.KmsKeyArn, ActionAfterCompletion: cur.ActionAfterCompletion})
	return err
}

func (w *workloadClient) TargetSchedule(ctx context.Context, name, target string, enabled bool) error {
	cur, err := w.scheduler.GetSchedule(ctx, &scheduler.GetScheduleInput{Name: aws.String(name)})
	if err != nil {
		return err
	}
	state := st.ScheduleStateDisabled
	if enabled {
		state = st.ScheduleStateEnabled
	}
	if cur.Target == nil {
		return errors.New("schedule has no target")
	}
	if aws.ToString(cur.Target.Arn) == target && cur.State == state {
		return nil
	}
	cur.Target.Arn = aws.String(target)
	_, err = w.scheduler.UpdateSchedule(ctx, &scheduler.UpdateScheduleInput{Name: cur.Name, GroupName: cur.GroupName, ScheduleExpression: cur.ScheduleExpression, ScheduleExpressionTimezone: cur.ScheduleExpressionTimezone, StartDate: cur.StartDate, EndDate: cur.EndDate, Description: cur.Description, FlexibleTimeWindow: cur.FlexibleTimeWindow, Target: cur.Target, State: state, KmsKeyArn: cur.KmsKeyArn, ActionAfterCompletion: cur.ActionAfterCompletion})
	return err
}
