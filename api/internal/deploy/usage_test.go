package deploy

import (
	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

type usageFake struct {
	*fakeStore
	inventory   []domain.App
	checkpoints map[string]time.Time
	events      []domain.UsageEvent
}

func (f *usageFake) ObserveUsage(_ context.Context, e domain.UsageEvent) error {
	f.events = append(f.events, e)
	return nil
}
func (f *usageFake) UsageCheckpoint(_ context.Context, id string, fallback time.Time) (time.Time, error) {
	if at, ok := f.checkpoints[id]; ok {
		return at, nil
	}
	return fallback, nil
}
func (f *usageFake) SaveUsageCheckpoint(_ context.Context, id string, at time.Time) error {
	if at.After(f.checkpoints[id]) {
		f.checkpoints[id] = at
	}
	return nil
}
func (f *usageFake) UnmeteredBuilds(context.Context) ([]domain.Deployment, error) { return nil, nil }
func (f *usageFake) UsageInventory(context.Context) ([]domain.App, error)         { return f.inventory, nil }
func (f *usageFake) UsageHostnames(_ context.Context, id string, from, to time.Time) ([]store.UsageHostname, error) {
	if id == "good" {
		return []store.UsageHostname{{Hostname: "custom.example", From: from.Add(30 * time.Minute), To: to}}, nil
	}
	return nil, nil
}

type usageMetrics struct{}

func (usageMetrics) Series(context.Context, []awsx.MetricQuery, time.Time, time.Time, int32) (map[string][]awsx.Point, error) {
	return map[string][]awsx.Point{}, nil
}
func (usageMetrics) ServiceTargetGroup(context.Context, string, string) (string, error) {
	return "", nil
}

type usageEgress struct {
	queries []string
	ends    []time.Time
}

func (f *usageEgress) Query(_ context.Context, _, query string, from, to time.Time, _ int32) ([]map[string]string, error) {
	f.queries = append(f.queries, query)
	f.ends = append(f.ends, to)
	if strings.Contains(query, "bad.") {
		return nil, errors.New("one source failed")
	}
	return []map[string]string{{"date": from.UTC().Format("2006-01-02"), "requestHour": strconv.Itoa(from.UTC().Hour()), "bytes": "100"}}, nil
}
func (*usageEgress) RunningTaskIPs(context.Context, string) ([]awsx.TaskIP, error) { return nil, nil }
func (*usageEgress) InterfaceIPs(context.Context, string) ([]string, error)        { return nil, nil }

func TestProviderCollectionIsolatesFailureAndUsesRequestTimeOwnership(t *testing.T) {
	h := newHarness(t)
	now := time.Date(2026, 9, 7, 12, 30, 0, 0, time.UTC)
	start := now.Truncate(time.Hour).Add(-2 * time.Hour)
	st := &usageFake{fakeStore: h.store, checkpoints: map[string]time.Time{"provider/bad": start, "provider/good": start}}
	for _, id := range []string{"bad", "good"} {
		st.inventory = append(st.inventory, domain.App{ID: id, WorkspaceID: "ws", Slug: id, Runtime: domain.RuntimeStatic, CreatedAt: now.Add(-24 * time.Hour)})
	}
	h.svc.store = st
	egress := &usageEgress{}
	h.svc.aws.Egress = egress
	h.svc.aws.Metrics = usageMetrics{}
	h.svc.cfg.CDNLogGroup = "logs"
	if err := h.svc.CollectProviderUsage(context.Background(), now); err == nil {
		t.Fatal("failed source was hidden")
	}
	if !st.checkpoints["provider/bad"].Equal(start) || !st.checkpoints["provider/good"].Equal(now.Truncate(time.Hour)) {
		t.Fatal("one failed app blocked or advanced the wrong checkpoint")
	}
	if len(st.events) != 2 {
		t.Fatalf("platform/custom hostname observations: %+v", st.events)
	}
	for _, query := range egress.queries {
		if !strings.Contains(query, "requestTime >=") || !strings.Contains(query, "concat(date") {
			t.Fatal("collector attributes by ingestion time")
		}
	}
	for _, until := range egress.ends {
		if !until.Equal(now) {
			t.Fatal("query missed late log deliveries")
		}
	}
	for _, event := range st.events {
		if event.AppID != "good" || event.Metric != "transfer_bytes" {
			t.Fatal("ownership crossed apps")
		}
	}
}

func TestProviderReplayCursorMakesProgress(t *testing.T) {
	h := newHarness(t)
	now := time.Date(2026, 9, 7, 12, 30, 0, 0, time.UTC)
	st := &usageFake{fakeStore: h.store, checkpoints: map[string]time.Time{"provider/replay": now.Truncate(time.Hour)}, inventory: []domain.App{{ID: "replay", WorkspaceID: "ws", Slug: "replay", Runtime: domain.RuntimeStatic, CreatedAt: now.Add(-3 * 24 * time.Hour)}}}
	h.svc.store = st
	h.svc.aws.Egress = &usageEgress{}
	h.svc.aws.Metrics = usageMetrics{}
	h.svc.cfg.CDNLogGroup = "logs"
	key := "replay/provider/replay/2026-09-07"
	if err := h.svc.CollectProviderUsage(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	first := st.checkpoints[key]
	if err := h.svc.CollectProviderUsage(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if !st.checkpoints[key].After(first) {
		t.Fatal("replay repeatedly collects the first day")
	}
}
