package awsx

import (
	"airstrip/api/internal/domain"
	"context"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQuotaSnapshotUsesAccountLimitsAndRejectsIncompleteReads(t *testing.T) {
	calls := 0
	var firstRead time.Time
	incomplete := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			firstRead = time.Now()
		}
		r.ParseForm()
		action := r.Form.Get("Action")
		target := r.Header.Get("X-Amz-Target")
		if action != "" {
			bodies := map[string]string{
				"DescribeAccountLimits": `<AccountLimits><member><Name>StackLimit</Name><Value>2000</Value></member></AccountLimits>`,
				"ListStacks":            `<StackSummaries><member><StackName>active</StackName><StackStatus>CREATE_COMPLETE</StackStatus></member><member><StackName>gone</StackName><StackStatus>DELETE_COMPLETE</StackStatus></member></StackSummaries>`,
				"DescribeTargetGroups":  `<TargetGroups/>`, "DescribeLoadBalancers": `<LoadBalancers/>`,
			}
			body := bodies[action]
			if action == "DescribeAccountLimits" && strings.Contains(r.Form.Get("Version"), "2015") {
				body = `<Limits><member><Name>rules-per-application-load-balancer</Name><Max>100</Max></member><member><Name>target-groups</Name><Max>3000</Max></member></Limits>`
			}
			if body == "" {
				t.Errorf("unexpected action %s", action)
			}
			w.Header().Set("Content-Type", "text/xml")
			fmt.Fprintf(w, "<%sResponse><%sResult>%s</%sResult></%sResponse>", action, action, body, action, action)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(target, "DescribeParameters"):
			fmt.Fprint(w, `{"Parameters":[{"Tier":"Standard"},{"Tier":"Advanced"}]}`)
		case strings.HasSuffix(target, "ListServiceQuotas"):
			if incomplete {
				fmt.Fprint(w, `{"Quotas":[]}`)
			} else {
				fmt.Fprint(w, `{"Quotas":[{"QuotaName":"Fargate On-Demand vCPU resource count","Value":6},{"QuotaName":"Fargate Spot vCPU resource count","Value":12}]}`)
			}
		case strings.HasSuffix(target, "ListClusters"):
			fmt.Fprint(w, `{"clusterArns":[]}`)
		case strings.Contains(r.URL.Path, "account-settings"):
			fmt.Fprint(w, `{"AccountLimit":{"TotalCodeSize":80000000000,"ConcurrentExecutions":1000,"UnreservedConcurrentExecutions":850},"AccountUsage":{"TotalCodeSize":12345}}`)
		default:
			t.Errorf("unexpected request %s %s", target, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	cfg := aws.Config{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}}
	endpoint := aws.String(server.URL)
	q := &quotaClient{
		cfn:    cloudformation.NewFromConfig(cfg, func(o *cloudformation.Options) { o.BaseEndpoint = endpoint }),
		ssm:    ssm.NewFromConfig(cfg, func(o *ssm.Options) { o.BaseEndpoint = endpoint }),
		lambda: lambda.NewFromConfig(cfg, func(o *lambda.Options) { o.BaseEndpoint = endpoint }),
		ecs:    ecs.NewFromConfig(cfg, func(o *ecs.Options) { o.BaseEndpoint = endpoint }),
		elb:    elb.NewFromConfig(cfg, func(o *elb.Options) { o.BaseEndpoint = endpoint }),
		quotas: servicequotas.NewFromConfig(cfg, func(o *servicequotas.Options) { o.BaseEndpoint = endpoint }),
	}
	sample, err := q.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sample.ObservedAt.After(firstRead) {
		t.Fatal("quota timestamp hides the age of the first provider observation")
	}
	if sample.Used["stacks"] != 1 || sample.Used["ssm_parameters"] != 1 || sample.Limits["lambda_reserved"] != 900 || sample.Used["lambda_reserved"] != 150 || sample.Limits["fargate_cpu"] != 6144 || sample.Limits["alb_rules"] != 100 {
		t.Fatalf("incorrect account capacity: %+v", sample)
	}
	first := calls
	if _, err := q.Snapshot(context.Background()); err != nil || calls != first {
		t.Fatal("fresh snapshot was not cached")
	}
	incomplete = true
	q.cached = domain.QuotaSnapshot{}
	if _, err := q.Snapshot(context.Background()); err == nil {
		t.Fatal("missing Fargate quota was treated as available capacity")
	}
}
