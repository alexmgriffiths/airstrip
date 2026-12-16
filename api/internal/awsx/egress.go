package awsx

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwltypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

// TaskIP is one running task's private address, attributed to its service.
type TaskIP struct {
	Service string // ECS service name, e.g. {platform}-app-echo
	TaskARN string
	IP      string
}

// Egress supports the per-app Egress tab: which task has which address
// right now, and Logs Insights queries over the VPC flow and DNS query logs.
type Egress interface {
	// RunningTaskIPs lists every running task in the cluster with its
	// private IPv4 address.
	RunningTaskIPs(ctx context.Context, cluster string) ([]TaskIP, error)
	// Query runs one Logs Insights query to completion and returns each
	// result row as field name -> value.
	Query(ctx context.Context, group, query string, start, end time.Time, limit int32) ([]map[string]string, error)
	// InterfaceIPs lists the private addresses of the VPC network
	// interfaces in one security group: a serverless app's functions run
	// in a group of their own, so those interfaces belong to it alone.
	InterfaceIPs(ctx context.Context, securityGroupID string) ([]string, error)
}

type egressClient struct {
	ecs  *ecs.Client
	logs *cloudwatchlogs.Client
	ec2  *ec2.Client
}

func (e *egressClient) InterfaceIPs(ctx context.Context, securityGroupID string) ([]string, error) {
	if e.ec2 == nil || securityGroupID == "" {
		return nil, nil
	}
	var out []string
	var token *string
	for {
		res, err := e.ec2.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{
			Filters:   []ec2types.Filter{{Name: aws.String("group-id"), Values: []string{securityGroupID}}},
			NextToken: token,
		})
		if err != nil {
			return nil, err
		}
		for _, ni := range res.NetworkInterfaces {
			if ip := aws.ToString(ni.PrivateIpAddress); ip != "" {
				out = append(out, ip)
			}
		}
		if res.NextToken == nil {
			return out, nil
		}
		token = res.NextToken
	}
}

func (e *egressClient) RunningTaskIPs(ctx context.Context, cluster string) ([]TaskIP, error) {
	var arns []string
	var token *string
	for {
		out, err := e.ecs.ListTasks(ctx, &ecs.ListTasksInput{Cluster: aws.String(cluster), DesiredStatus: ecstypes.DesiredStatusRunning, NextToken: token})
		if err != nil {
			return nil, err
		}
		arns = append(arns, out.TaskArns...)
		if out.NextToken == nil {
			break
		}
		token = out.NextToken
	}
	res := []TaskIP{}
	for i := 0; i < len(arns); i += 100 {
		end := min(i+100, len(arns))
		out, err := e.ecs.DescribeTasks(ctx, &ecs.DescribeTasksInput{Cluster: aws.String(cluster), Tasks: arns[i:end]})
		if err != nil {
			return nil, err
		}
		for _, t := range out.Tasks {
			// Keyed by task definition family (= the service name), so one-off
			// job tasks count toward their app as well as service tasks.
			svc := familyOf(aws.ToString(t.TaskDefinitionArn))
			for _, a := range t.Attachments {
				for _, d := range a.Details {
					if aws.ToString(d.Name) == "privateIPv4Address" && aws.ToString(d.Value) != "" {
						res = append(res, TaskIP{Service: svc, TaskARN: aws.ToString(t.TaskArn), IP: aws.ToString(d.Value)})
					}
				}
			}
		}
	}
	return res, nil
}

func (e *egressClient) Query(ctx context.Context, group, query string, start, end time.Time, limit int32) ([]map[string]string, error) {
	sq, err := e.logs.StartQuery(ctx, &cloudwatchlogs.StartQueryInput{
		LogGroupName: aws.String(group),
		QueryString:  aws.String(query),
		StartTime:    aws.Int64(start.Unix()),
		EndTime:      aws.Int64(end.Unix()),
		Limit:        aws.Int32(limit),
	})
	if err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			// Best effort; the query would time itself out anyway.
			stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, _ = e.logs.StopQuery(stopCtx, &cloudwatchlogs.StopQueryInput{QueryId: sq.QueryId})
			cancel()
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		res, err := e.logs.GetQueryResults(ctx, &cloudwatchlogs.GetQueryResultsInput{QueryId: sq.QueryId})
		if err != nil {
			return nil, err
		}
		switch res.Status {
		case cwltypes.QueryStatusComplete:
			rows := make([]map[string]string, 0, len(res.Results))
			for _, r := range res.Results {
				row := make(map[string]string, len(r))
				for _, f := range r {
					row[aws.ToString(f.Field)] = aws.ToString(f.Value)
				}
				rows = append(rows, row)
			}
			return rows, nil
		case cwltypes.QueryStatusFailed, cwltypes.QueryStatusCancelled, cwltypes.QueryStatusTimeout, cwltypes.QueryStatusUnknown:
			return nil, errors.New("log query " + string(res.Status))
		}
	}
}
