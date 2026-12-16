package deploy

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
)

const jobEvent = `{"source":"aws.ecs","detail-type":"ECS Task State Change","account":"123456789012","region":"us-east-1","detail":{"clusterArn":"arn:aws:ecs:us-east-1:123456789012:cluster/test","taskArn":"arn:aws:ecs:us-east-1:123456789012:task/test/123","taskDefinitionArn":"arn:aws:ecs:us-east-1:123456789012:task-definition/airstrip-app-demo:4","group":"job:nightly","lastStatus":"STOPPED","cpu":"256","createdAt":"2026-09-01T12:00:00Z","startedAt":"2026-09-01T12:00:10Z","stoppedAt":"2026-09-01T12:02:10Z","overrides":{"containerOverrides":[{"environment":[{"name":"SECRET","value":"do-not-retain"}]}]}}}`

type jobEvidenceStore struct {
	*fakeStore
	err   error
	slug  string
	task  domain.JobUsage
	calls int
}

func (f *jobEvidenceStore) ObserveJobUsage(_ context.Context, slug string, task domain.JobUsage) error {
	f.calls++
	f.slug, f.task = slug, task
	return f.err
}

type fakeUsageQueue struct {
	messages []awsx.UsageMessage
	deleted  []string
	err      error
}

func (q *fakeUsageQueue) Receive(context.Context, string) ([]awsx.UsageMessage, error) {
	return q.messages, nil
}
func (q *fakeUsageQueue) Delete(_ context.Context, _, receipt string) error {
	if q.err != nil {
		return q.err
	}
	q.deleted = append(q.deleted, receipt)
	return nil
}
func jobUsageService() (*Service, *jobEvidenceStore, *fakeUsageQueue) {
	st := &jobEvidenceStore{fakeStore: newFakeStore()}
	q := &fakeUsageQueue{}
	return &Service{store: st, aws: &awsx.Clients{UsageQueue: q}, log: slog.Default(), cfg: config.Config{PlatformName: "airstrip", AWSRegion: "us-east-1", AWSAccountID: "123456789012", ECSClusterARN: "arn:aws:ecs:us-east-1:123456789012:cluster/test", JobUsageQueueURL: "local-test"}}, st, q
}

func TestJobUsageEventTrustAndAttribution(t *testing.T) {
	s, st, _ := jobUsageService()
	if err := s.consumeJobUsage(context.Background(), awsx.UsageMessage{Body: jobEvent}); err != nil {
		t.Fatal(err)
	}
	if st.slug != "demo" || st.task.CPU != 256 || st.task.StoppedAt.Sub(st.task.StartedAt).Seconds() != 120 {
		t.Fatalf("bad attribution: %s %+v", st.slug, st.task)
	}
	for _, pair := range [][2]string{
		{`"source":"aws.ecs"`, `"source":"customer"`},
		{`"account":"123456789012"`, `"account":"000000000000"`},
		{`"region":"us-east-1"`, `"region":"us-west-2"`},
		{`cluster/test`, `cluster/other`},
		{`task/test/123`, `task/other/123`},
		{`task-definition/airstrip-app-demo:4`, `task-definition/airstrip-control-plane:4`},
		{`task-definition/airstrip-app-demo:4`, `task-definition/airstrip-app-demo:no-revision`},
		{`job:nightly`, `service:demo`},
		{`"STOPPED"`, `"RUNNING"`},
		{`"cpu":"256"`, `"cpu":"unknown"`},
	} {
		before := st.calls
		if err := s.consumeJobUsage(context.Background(), awsx.UsageMessage{Body: strings.Replace(jobEvent, pair[0], pair[1], 1)}); err == nil {
			t.Errorf("accepted invalid event: %s", pair[1])
		}
		if st.calls != before {
			t.Errorf("invalid event reached billing: %s", pair[1])
		}
	}
}

func TestJobUsageAcknowledgesOnlyCommittedEvidence(t *testing.T) {
	s, st, q := jobUsageService()
	ctx := context.Background()
	q.messages = []awsx.UsageMessage{{Body: `invalid`, Receipt: "poison"}, {Body: jobEvent, Receipt: "valid"}}
	st.err = errors.New("database unavailable")
	if err := s.collectJobUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if len(q.deleted) != 0 {
		t.Fatal("acknowledged failed persistence")
	}
	st.err = nil
	q.err = errors.New("lost acknowledgement")
	if err := s.collectJobUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if len(q.deleted) != 0 {
		t.Fatal("test acknowledgement unexpectedly succeeded")
	}
	q.err = nil
	if err := s.collectJobUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if len(q.deleted) != 1 || q.deleted[0] != "valid" {
		t.Fatalf("poison event blocked healthy evidence or was acknowledged: %v", q.deleted)
	}
	if st.calls != 3 {
		t.Fatalf("lost acknowledgement did not retry: %d", st.calls)
	}
}
