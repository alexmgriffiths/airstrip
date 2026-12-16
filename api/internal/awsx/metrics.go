package awsx

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
)

// Point is one bucket of a metric series.
type Point struct {
	Time  time.Time
	Value float64
}

// MetricQuery names one CloudWatch metric to fetch.
type MetricQuery struct {
	ID         string // result key, [a-z][a-z0-9_]*
	Namespace  string
	Metric     string
	Stat       string // "Average", "Sum", ...
	Dimensions map[string]string
}

// Metrics reads CloudWatch series for the Metrics tab and resolves the
// ALB target group an app's ECS service is attached to.
type Metrics interface {
	Series(ctx context.Context, queries []MetricQuery, start, end time.Time, periodSeconds int32) (map[string][]Point, error)
	// ServiceTargetGroup returns the target group ARN of a service, "" if none.
	ServiceTargetGroup(ctx context.Context, cluster, service string) (string, error)
}

type metricClient struct {
	cw  *cloudwatch.Client
	ecs *ecs.Client
}

func (m *metricClient) Series(ctx context.Context, queries []MetricQuery, start, end time.Time, period int32) (map[string][]Point, error) {
	qs := make([]cwtypes.MetricDataQuery, 0, len(queries))
	for _, q := range queries {
		dims := make([]cwtypes.Dimension, 0, len(q.Dimensions))
		for k, v := range q.Dimensions {
			dims = append(dims, cwtypes.Dimension{Name: aws.String(k), Value: aws.String(v)})
		}
		qs = append(qs, cwtypes.MetricDataQuery{
			Id: aws.String(q.ID),
			MetricStat: &cwtypes.MetricStat{
				Metric: &cwtypes.Metric{Namespace: aws.String(q.Namespace), MetricName: aws.String(q.Metric), Dimensions: dims},
				Period: aws.Int32(period),
				Stat:   aws.String(q.Stat),
			},
			ReturnData: aws.Bool(true),
		})
	}
	out := map[string][]Point{}
	in := &cloudwatch.GetMetricDataInput{
		MetricDataQueries: qs,
		StartTime:         aws.Time(start),
		EndTime:           aws.Time(end),
		ScanBy:            cwtypes.ScanByTimestampAscending,
	}
	for page := 0; page < 20; page++ {
		res, err := m.cw.GetMetricData(ctx, in)
		if err != nil {
			return nil, err
		}
		for _, r := range res.MetricDataResults {
			if r.StatusCode != cwtypes.StatusCodeComplete && r.StatusCode != cwtypes.StatusCodePartialData {
				return nil, fmt.Errorf("metric %s unavailable: %s", aws.ToString(r.Id), r.StatusCode)
			}
			id := aws.ToString(r.Id)
			for i := range r.Timestamps {
				out[id] = append(out[id], Point{Time: r.Timestamps[i], Value: r.Values[i]})
			}
		}
		if res.NextToken == nil {
			for _, r := range res.MetricDataResults {
				if r.StatusCode != cwtypes.StatusCodeComplete {
					return nil, fmt.Errorf("incomplete metric %s", aws.ToString(r.Id))
				}
			}
			break
		}
		if page == 19 {
			return nil, fmt.Errorf("metric query exceeded pagination limit")
		}
		in.NextToken = res.NextToken
	}
	for id := range out {
		sort.Slice(out[id], func(i, j int) bool { return out[id][i].Time.Before(out[id][j].Time) })
	}
	return out, nil
}

func (m *metricClient) ServiceTargetGroup(ctx context.Context, cluster, service string) (string, error) {
	res, err := m.ecs.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String(cluster), Services: []string{service}})
	if err != nil {
		return "", err
	}
	for _, s := range res.Services {
		for _, lb := range s.LoadBalancers {
			if arn := aws.ToString(lb.TargetGroupArn); arn != "" {
				return arn, nil
			}
		}
	}
	return "", nil
}

// ArnSuffix returns the part of an ELB ARN CloudWatch uses as a dimension:
// "app/name/id" for a load balancer, "targetgroup/name/id" for a target
// group. Listener ARNs also resolve to their load balancer.
func ArnSuffix(arn string) string {
	i := strings.LastIndex(arn, ":")
	if i < 0 {
		return ""
	}
	s := arn[i+1:]
	if strings.HasPrefix(s, "listener/") {
		parts := strings.Split(strings.TrimPrefix(s, "listener/"), "/")
		if len(parts) >= 3 {
			return strings.Join(parts[:3], "/")
		}
	}
	if strings.HasPrefix(s, "loadbalancer/") {
		return strings.TrimPrefix(s, "loadbalancer/")
	}
	return s
}
