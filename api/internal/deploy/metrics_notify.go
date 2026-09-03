package deploy

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"runway/api/internal/awsx"
	"runway/api/internal/domain"
	"runway/api/internal/notify"
)

// --- metrics -----------------------------------------------------------------

// MetricRange is one of the preset windows the Metrics tab offers.
type MetricRange struct {
	Name   string
	Length time.Duration
	Period int32 // seconds per bucket
}

var MetricRanges = []MetricRange{
	{"1h", time.Hour, 60},
	{"6h", 6 * time.Hour, 300},
	{"24h", 24 * time.Hour, 900},
	{"7d", 7 * 24 * time.Hour, 3600},
}

type MetricPoint struct {
	T time.Time `json:"t"`
	V float64   `json:"v"`
}

type MetricMarker struct {
	Number int       `json:"number"`
	At     time.Time `json:"at"`
	Status string    `json:"status"`
}

type MetricsResult struct {
	Range         string                   `json:"range"`
	PeriodSeconds int32                    `json:"periodSeconds"`
	Start         time.Time                `json:"start"`
	End           time.Time                `json:"end"`
	Series        map[string][]MetricPoint `json:"series"` // cpu, memory (percent), requests, errors5xx (counts)
	Deployments   []MetricMarker           `json:"deployments"`
}

// Metrics reads CPU and memory from ECS and request counts from the ALB
// target group for one preset window.
func (s *Service) Metrics(ctx context.Context, app domain.App, rangeName string) (MetricsResult, error) {
	if s.aws == nil {
		return MetricsResult{}, ErrAWSUnavailable
	}
	var r MetricRange
	for _, cand := range MetricRanges {
		if cand.Name == rangeName {
			r = cand
		}
	}
	if r.Name == "" {
		r = MetricRanges[0]
	}
	end := time.Now().Truncate(time.Minute)
	start := end.Add(-r.Length)
	service := s.cfg.PlatformName + "-app-" + app.Name

	queries := []awsx.MetricQuery{
		{ID: "cpu", Namespace: "AWS/ECS", Metric: "CPUUtilization", Stat: "Average", Dimensions: map[string]string{"ClusterName": s.cfg.ECSCluster, "ServiceName": service}},
		{ID: "memory", Namespace: "AWS/ECS", Metric: "MemoryUtilization", Stat: "Average", Dimensions: map[string]string{"ClusterName": s.cfg.ECSCluster, "ServiceName": service}},
	}
	if tg, err := s.aws.Metrics.ServiceTargetGroup(ctx, s.cfg.ECSCluster, service); err == nil && tg != "" {
		dims := map[string]string{"LoadBalancer": awsx.ArnSuffix(s.cfg.AlbListenerArn), "TargetGroup": awsx.ArnSuffix(tg)}
		queries = append(queries,
			awsx.MetricQuery{ID: "requests", Namespace: "AWS/ApplicationELB", Metric: "RequestCount", Stat: "Sum", Dimensions: dims},
			awsx.MetricQuery{ID: "errors5xx", Namespace: "AWS/ApplicationELB", Metric: "HTTPCode_Target_5XX_Count", Stat: "Sum", Dimensions: dims},
		)
	}
	raw, err := s.aws.Metrics.Series(ctx, queries, start, end, r.Period)
	if err != nil {
		return MetricsResult{}, err
	}
	out := MetricsResult{Range: r.Name, PeriodSeconds: r.Period, Start: start, End: end, Series: map[string][]MetricPoint{}, Deployments: []MetricMarker{}}
	for _, id := range []string{"cpu", "memory", "requests", "errors5xx"} {
		pts := make([]MetricPoint, 0, len(raw[id]))
		for _, p := range raw[id] {
			pts = append(pts, MetricPoint{T: p.Time, V: p.Value})
		}
		out.Series[id] = pts
	}
	deps, err := s.store.ListDeployments(ctx, app.ID, 50)
	if err == nil {
		for _, d := range deps {
			if d.FinishedAt != nil && d.RolloutStatus == domain.PhaseSucceeded && d.FinishedAt.After(start) {
				out.Deployments = append(out.Deployments, MetricMarker{Number: d.Number, At: *d.FinishedAt, Status: string(d.Status())})
			}
		}
	}
	return out, nil
}

// --- notifications -----------------------------------------------------------

const slackParam = "_platform/SLACK_WEBHOOK_URL"

// The webhook lives in SSM next to the app secrets, cached briefly so the
// worker does not hit SSM on every state change.
type webhookCache struct {
	mu      sync.Mutex
	url     string
	fetched time.Time
}

func (s *Service) slackWebhook(ctx context.Context) string {
	if s.aws == nil {
		return ""
	}
	s.webhook.mu.Lock()
	defer s.webhook.mu.Unlock()
	if time.Since(s.webhook.fetched) < time.Minute {
		return s.webhook.url
	}
	url, err := s.aws.SSM.GetSecure(ctx, s.cfg.SSMAppsRoot+"/"+slackParam)
	if err != nil && !errors.Is(err, awsx.ErrNotFound) {
		s.log.Warn("read slack webhook", "err", err)
		return s.webhook.url
	}
	s.webhook.url, s.webhook.fetched = url, time.Now()
	return url
}

// SlackConfigured reports whether a webhook is set, without revealing it.
func (s *Service) SlackConfigured(ctx context.Context) bool { return s.slackWebhook(ctx) != "" }

// SetSlackWebhook stores (or with "" removes) the sandbox-wide webhook.
func (s *Service) SetSlackWebhook(ctx context.Context, actor domain.User, url string) error {
	if s.aws == nil {
		return ErrAWSUnavailable
	}
	url = strings.TrimSpace(url)
	name := s.cfg.SSMAppsRoot + "/" + slackParam
	var err error
	if url == "" {
		err = s.aws.SSM.Delete(ctx, name)
	} else {
		if !strings.HasPrefix(url, "https://hooks.slack.com/") {
			return errors.New("that is not a Slack incoming webhook URL")
		}
		err = s.aws.SSM.PutSecure(ctx, name, url, map[string]string{"platform": s.cfg.PlatformName, "stage": s.cfg.Stage})
	}
	if err != nil {
		return err
	}
	s.webhook.mu.Lock()
	s.webhook.url, s.webhook.fetched = url, time.Now()
	s.webhook.mu.Unlock()
	s.audit(ctx, actor, "notifications.slack", nil, map[string]any{"configured": url != ""})
	return nil
}

// TestSlack posts a hello to the configured webhook.
func (s *Service) TestSlack(ctx context.Context, actor domain.User) error {
	url := s.slackWebhook(ctx)
	if url == "" {
		return ErrNotAttached
	}
	return notify.Send(ctx, url, notify.Test(actor.Email))
}

// SetNotify turns the app's deployment notifications on or off.
func (s *Service) SetNotify(ctx context.Context, actor domain.User, app domain.App, on bool) (domain.App, error) {
	if err := s.store.SetAppNotify(ctx, app.ID, on); err != nil {
		return domain.App{}, err
	}
	s.audit(ctx, actor, "notifications.app", &app, map[string]any{"on": on})
	return s.store.GetAppByID(ctx, app.ID)
}

// notifyDeployment posts one event, if the app has not opted out and a
// webhook exists. Failures are logged, never surfaced: a Slack outage must
// not affect a deployment.
func (s *Service) notifyDeployment(ctx context.Context, app domain.App, d domain.Deployment, ev notify.Event, reason string) {
	if !app.Notify {
		return
	}
	url := s.slackWebhook(ctx)
	if url == "" {
		return
	}
	links := notify.Links{
		App:         s.AppURL(app),
		Deployments: s.cfg.PublicURL + "/apps/" + app.Name + "/deployments",
	}
	if app.RepoFullName != "" && d.CommitSHA != "" {
		links.Commit = "https://github.com/" + app.RepoFullName + "/commit/" + d.CommitSHA
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := notify.Send(ctx, url, notify.Deployment(app, d, ev, reason, links)); err != nil {
			s.log.Warn("slack notification failed", "app", app.Name, "deployment", d.Number, "err", err)
		}
	}()
}
