package awsx

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"airstrip/api/internal/domain"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type Quotas interface {
	Snapshot(context.Context) (domain.QuotaSnapshot, error)
	PackageBytes(context.Context, string, []string) (int64, error)
}
type quotaClient struct {
	mu     sync.Mutex
	cached domain.QuotaSnapshot
	ecs    *ecs.Client
	elb    *elb.Client
	quotas *servicequotas.Client
	cfn    *cloudformation.Client
	lambda *lambda.Client
	ssm    *ssm.Client
	s3     *s3.Client
}

func (q *quotaClient) PackageBytes(ctx context.Context, bucket string, keys []string) (int64, error) {
	var total int64
	for _, key := range keys {
		out, err := q.s3.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
		if err != nil {
			return 0, err
		}
		if out.ContentLength == nil || *out.ContentLength < 0 {
			return 0, fmt.Errorf("function package size unavailable")
		}
		total += *out.ContentLength
	}
	return total, nil
}

func (q *quotaClient) Snapshot(ctx context.Context) (domain.QuotaSnapshot, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.cached.ObservedAt.IsZero() && time.Since(q.cached.ObservedAt) < 30*time.Second {
		return q.cached, nil
	}
	// Date the snapshot before its first read. A long pagination pass must not
	// make earlier observations appear fresh or hide intervening reservations.
	out := domain.QuotaSnapshot{ObservedAt: time.Now().UTC(), Limits: map[string]int64{"ssm_parameters": 10000}, Used: map[string]int64{"ssm_parameters": 0, "stacks": 0}}
	limits := cloudformation.NewDescribeAccountLimitsPaginator(q.cfn, &cloudformation.DescribeAccountLimitsInput{})
	for limits.HasMorePages() {
		p, err := limits.NextPage(ctx)
		if err != nil {
			return out, err
		}
		for _, l := range p.AccountLimits {
			if aws.ToString(l.Name) == "StackLimit" {
				out.Limits["stacks"] = int64(aws.ToInt32(l.Value))
			}
		}
	}
	if out.Limits["stacks"] <= 0 {
		return out, fmt.Errorf("CloudFormation stack quota unavailable")
	}
	stacks := cloudformation.NewListStacksPaginator(q.cfn, &cloudformation.ListStacksInput{})
	for stacks.HasMorePages() {
		p, err := stacks.NextPage(ctx)
		if err != nil {
			return out, err
		}
		for _, s := range p.StackSummaries {
			if s.StackStatus != cftypes.StackStatusDeleteComplete {
				out.Used["stacks"]++
			}
		}
	}
	params := ssm.NewDescribeParametersPaginator(q.ssm, &ssm.DescribeParametersInput{MaxResults: aws.Int32(50)})
	for params.HasMorePages() {
		p, err := params.NextPage(ctx)
		if err != nil {
			return out, err
		}
		for _, v := range p.Parameters {
			if v.Tier != ssmtypes.ParameterTierAdvanced {
				out.Used["ssm_parameters"]++
			}
		}
	}
	account, err := q.lambda.GetAccountSettings(ctx, &lambda.GetAccountSettingsInput{})
	if err != nil {
		return out, err
	}
	if account.AccountLimit == nil || account.AccountUsage == nil || account.AccountLimit.UnreservedConcurrentExecutions == nil {
		return out, fmt.Errorf("Lambda account quota information unavailable")
	}
	out.Limits["lambda_code_bytes"] = account.AccountLimit.TotalCodeSize
	out.Used["lambda_code_bytes"] = account.AccountUsage.TotalCodeSize
	// AWS retains 100 executions for functions without a reservation. New
	// accounts with lower limits correctly refuse reserved deployments here.
	out.Limits["lambda_reserved"] = max(0, int64(account.AccountLimit.ConcurrentExecutions)-100)
	out.Used["lambda_reserved"] = max(0, int64(account.AccountLimit.ConcurrentExecutions)-int64(*account.AccountLimit.UnreservedConcurrentExecutions))
	if err := q.containerQuotas(ctx, &out); err != nil {
		return out, err
	}
	q.cached = out
	return out, nil
}

func (q *quotaClient) containerQuotas(ctx context.Context, out *domain.QuotaSnapshot) error {
	if q.quotas == nil || q.ecs == nil || q.elb == nil {
		return fmt.Errorf("container quota clients unavailable")
	}
	pager := servicequotas.NewListServiceQuotasPaginator(q.quotas, &servicequotas.ListServiceQuotasInput{ServiceCode: aws.String("fargate")})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, quota := range page.Quotas {
			metric := ""
			switch aws.ToString(quota.QuotaName) {
			case "Fargate On-Demand vCPU resource count":
				metric = "fargate_cpu"
			case "Fargate Spot vCPU resource count":
				metric = "fargate_spot_cpu"
			}
			if metric != "" {
				out.Limits[metric] = int64(aws.ToFloat64(quota.Value) * 1024)
				out.Used[metric] = 0
			}
		}
	}
	for _, metric := range []string{"fargate_cpu", "fargate_spot_cpu"} {
		if _, ok := out.Limits[metric]; !ok {
			return fmt.Errorf("quota %s unavailable", metric)
		}
	}
	clusters := ecs.NewListClustersPaginator(q.ecs, &ecs.ListClustersInput{})
	for clusters.HasMorePages() {
		page, err := clusters.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, cluster := range page.ClusterArns {
			tasks := ecs.NewListTasksPaginator(q.ecs, &ecs.ListTasksInput{Cluster: aws.String(cluster)})
			for tasks.HasMorePages() {
				page, err := tasks.NextPage(ctx)
				if err != nil {
					return err
				}
				if len(page.TaskArns) == 0 {
					continue
				}
				result, err := q.ecs.DescribeTasks(ctx, &ecs.DescribeTasksInput{Cluster: aws.String(cluster), Tasks: page.TaskArns})
				if err != nil {
					return err
				}
				if len(result.Failures) > 0 {
					return fmt.Errorf("task capacity observation incomplete")
				}
				for _, task := range result.Tasks {
					if string(task.LaunchType) != "FARGATE" && aws.ToString(task.CapacityProviderName) != "FARGATE_SPOT" && aws.ToString(task.CapacityProviderName) != "FARGATE" {
						continue
					}
					cpu, err := strconv.ParseInt(aws.ToString(task.Cpu), 10, 64)
					if err != nil {
						return fmt.Errorf("task CPU observation unavailable")
					}
					metric := "fargate_cpu"
					if aws.ToString(task.CapacityProviderName) == "FARGATE_SPOT" {
						metric = "fargate_spot_cpu"
					}
					out.Used[metric] += cpu
				}
			}
		}
	}
	limits := elb.NewDescribeAccountLimitsPaginator(q.elb, &elb.DescribeAccountLimitsInput{})
	for limits.HasMorePages() {
		page, err := limits.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, limit := range page.Limits {
			metric := ""
			switch aws.ToString(limit.Name) {
			case "rules-per-application-load-balancer":
				metric = "alb_rules"
			case "target-groups":
				metric = "target_groups"
			}
			if metric != "" {
				n, err := strconv.ParseInt(aws.ToString(limit.Max), 10, 64)
				if err != nil {
					return err
				}
				out.Limits[metric] = n
				out.Used[metric] = 0
			}
		}
	}
	for _, metric := range []string{"alb_rules", "target_groups"} {
		if _, ok := out.Limits[metric]; !ok {
			return fmt.Errorf("quota %s unavailable", metric)
		}
	}
	targets := elb.NewDescribeTargetGroupsPaginator(q.elb, &elb.DescribeTargetGroupsInput{})
	for targets.HasMorePages() {
		page, err := targets.NextPage(ctx)
		if err != nil {
			return err
		}
		out.Used["target_groups"] += int64(len(page.TargetGroups))
	}
	balancers := elb.NewDescribeLoadBalancersPaginator(q.elb, &elb.DescribeLoadBalancersInput{})
	for balancers.HasMorePages() {
		page, err := balancers.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, lb := range page.LoadBalancers {
			if string(lb.Type) != "application" {
				continue
			}
			var count int64
			listeners := elb.NewDescribeListenersPaginator(q.elb, &elb.DescribeListenersInput{LoadBalancerArn: lb.LoadBalancerArn})
			for listeners.HasMorePages() {
				page, err := listeners.NextPage(ctx)
				if err != nil {
					return err
				}
				for _, listener := range page.Listeners {
					rules := elb.NewDescribeRulesPaginator(q.elb, &elb.DescribeRulesInput{ListenerArn: listener.ListenerArn})
					for rules.HasMorePages() {
						page, err := rules.NextPage(ctx)
						if err != nil {
							return err
						}
						for _, rule := range page.Rules {
							if !aws.ToBool(rule.IsDefault) {
								count++
							}
						}
					}
				}
			}
			out.Used["alb_rules"] = max(out.Used["alb_rules"], count)
		}
	}
	return nil
}
