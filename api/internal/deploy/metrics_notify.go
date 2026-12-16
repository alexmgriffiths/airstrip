package deploy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/notify"
	"airstrip/api/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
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
	Range         string    `json:"range"`
	PeriodSeconds int32     `json:"periodSeconds"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
	// Runtime says which series exist. Every runtime has requests,
	// errors5xx (counts) and latency (ms, p50 or average). A container adds
	// cpu and memory (percent); serverless adds concurrency (copies running
	// at once); static adds bytes (served) and cacheHits (count).
	Runtime     string                   `json:"runtime"`
	Series      map[string][]MetricPoint `json:"series"`
	Deployments []MetricMarker           `json:"deployments"`
}

// Metrics reads one preset window of the app's numbers from where its
// runtime keeps them: ECS and the load balancer for a container, Lambda for
// serverless, the CDN's access log for a static site.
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
	out := MetricsResult{Range: r.Name, PeriodSeconds: r.Period, Start: start, End: end, Runtime: string(app.Runtime.OrDefault()), Series: map[string][]MetricPoint{}, Deployments: []MetricMarker{}}

	var queries []awsx.MetricQuery
	var ids []string
	switch app.Runtime.OrDefault() {
	case domain.RuntimeServerless:
		fn := map[string]string{"FunctionName": s.functionName(app, "server")}
		queries = []awsx.MetricQuery{
			{ID: "requests", Namespace: "AWS/Lambda", Metric: "Invocations", Stat: "Sum", Dimensions: fn},
			{ID: "errors5xx", Namespace: "AWS/Lambda", Metric: "Errors", Stat: "Sum", Dimensions: fn},
			{ID: "latency", Namespace: "AWS/Lambda", Metric: "Duration", Stat: "Average", Dimensions: fn},
			{ID: "concurrency", Namespace: "AWS/Lambda", Metric: "ConcurrentExecutions", Stat: "Maximum", Dimensions: fn},
		}
		ids = []string{"requests", "errors5xx", "latency", "concurrency"}
	case domain.RuntimeStatic:
		series, err := s.edgeSeries(ctx, app, start, end, r.Period)
		if err != nil {
			return MetricsResult{}, err
		}
		for k, v := range series {
			out.Series[k] = v
		}
		for _, id := range []string{"requests", "errors5xx", "latency", "bytes", "cacheHits"} {
			if out.Series[id] == nil {
				out.Series[id] = []MetricPoint{}
			}
		}
	default:
		service := s.serviceName(app)
		queries = []awsx.MetricQuery{
			{ID: "cpu", Namespace: "AWS/ECS", Metric: "CPUUtilization", Stat: "Average", Dimensions: map[string]string{"ClusterName": s.cfg.ECSCluster, "ServiceName": service}},
			{ID: "memory", Namespace: "AWS/ECS", Metric: "MemoryUtilization", Stat: "Average", Dimensions: map[string]string{"ClusterName": s.cfg.ECSCluster, "ServiceName": service}},
		}
		if tg, err := s.aws.Metrics.ServiceTargetGroup(ctx, s.cfg.ECSCluster, service); err == nil && tg != "" {
			dims := map[string]string{"LoadBalancer": awsx.ArnSuffix(s.cfg.AlbListenerArn), "TargetGroup": awsx.ArnSuffix(tg)}
			queries = append(queries,
				awsx.MetricQuery{ID: "requests", Namespace: "AWS/ApplicationELB", Metric: "RequestCount", Stat: "Sum", Dimensions: dims},
				awsx.MetricQuery{ID: "errors5xx", Namespace: "AWS/ApplicationELB", Metric: "HTTPCode_Target_5XX_Count", Stat: "Sum", Dimensions: dims},
				awsx.MetricQuery{ID: "latency", Namespace: "AWS/ApplicationELB", Metric: "TargetResponseTime", Stat: "Average", Dimensions: dims},
			)
		}
		ids = []string{"cpu", "memory", "requests", "errors5xx", "latency"}
	}
	if len(queries) > 0 {
		raw, err := s.aws.Metrics.Series(ctx, queries, start, end, r.Period)
		if err != nil {
			return MetricsResult{}, err
		}
		for _, id := range ids {
			pts := make([]MetricPoint, 0, len(raw[id]))
			for _, p := range raw[id] {
				v := p.Value
				if id == "latency" && app.Runtime.OrDefault() == domain.RuntimeContainer {
					v *= 1000 // the load balancer reports seconds
				}
				pts = append(pts, MetricPoint{T: p.Time, V: v})
			}
			out.Series[id] = pts
		}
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

// edgeSeries is a static site's numbers, from the CDN's access log: one
// Logs Insights query bucketed by the window's period, filtered to the
// app's hostnames.
func (s *Service) edgeSeries(ctx context.Context, app domain.App, start, end time.Time, period int32) (map[string][]MetricPoint, error) {
	if s.cfg.CDNLogGroup == "" || s.aws.Egress == nil {
		return nil, nil
	}
	hosts := []string{s.hostname(app)}
	if s.ExtraHosts != nil {
		if extra, err := s.ExtraHosts(ctx, app.ID); err == nil {
			hosts = append(hosts, extra...)
		}
	}
	quoted := make([]string, 0, len(hosts))
	for _, h := range hosts {
		quoted = append(quoted, `"`+strings.ToLower(h)+`"`)
	}
	query := fmt.Sprintf(`filter x-host-header in [%s]
		| stats count() as requests, sum(sc-status >= 500) as errors, avg(time-taken) as latency, sum(sc-bytes) as bytes, sum(x-edge-result-type like /Hit/) as hits by bin(%ds) as t
		| sort t asc`, strings.Join(quoted, ", "), period)
	rows, err := s.aws.Egress.Query(ctx, s.cfg.CDNLogGroup, query, start, end, 2000)
	if err != nil {
		return nil, err
	}
	out := map[string][]MetricPoint{}
	for _, r := range rows {
		t, err := time.Parse("2006-01-02 15:04:05.000", r["t"])
		if err != nil {
			continue
		}
		add := func(id, field string, scale float64) {
			var v float64
			fmt.Sscanf(r[field], "%g", &v)
			out[id] = append(out[id], MetricPoint{T: t, V: v * scale})
		}
		add("requests", "requests", 1)
		add("errors5xx", "errors", 1)
		add("latency", "latency", 1000)
		add("bytes", "bytes", 1)
		add("cacheHits", "hits", 1)
	}
	return out, nil
}

// --- notifications -----------------------------------------------------------

const slackParam = "SLACK_WEBHOOK_URL"

// Each workspace's webhook lives in SSM under the workspaces root, cached
// briefly so the worker does not hit SSM on every state change.
type webhookCache struct {
	mu   sync.Mutex
	urls map[string]webhookEntry // by workspace id
}

type webhookEntry struct {
	url     string
	fetched time.Time
}

// slackParamName is where one workspace's webhook is stored.
func (s *Service) slackParamName(workspaceID string) string {
	return s.cfg.SSMWorkspacesRoot + "/" + workspaceID + "/" + slackParam
}

func (s *Service) slackWebhook(ctx context.Context, workspaceID string) string {
	if s.aws == nil || workspaceID == "" {
		return ""
	}
	s.webhook.mu.Lock()
	defer s.webhook.mu.Unlock()
	if s.webhook.urls == nil {
		s.webhook.urls = map[string]webhookEntry{}
	}
	if e, ok := s.webhook.urls[workspaceID]; ok && time.Since(e.fetched) < time.Minute {
		return e.url
	}
	url, err := s.aws.SSM.GetSecure(ctx, s.slackParamName(workspaceID))
	if err != nil && !errors.Is(err, awsx.ErrNotFound) {
		s.log.Warn("read slack webhook", "workspace", workspaceID, "err", err)
		return s.webhook.urls[workspaceID].url
	}
	s.webhook.urls[workspaceID] = webhookEntry{url: url, fetched: time.Now()}
	return url
}

// SlackWebhook is a workspace's webhook URL ("" when none is set), for the
// other components that post to its channel.
func (s *Service) SlackWebhook(ctx context.Context, workspaceID string) string {
	return s.slackWebhook(ctx, workspaceID)
}

// SlackConfigured reports whether a workspace has a webhook, without revealing it.
func (s *Service) SlackConfigured(ctx context.Context, workspaceID string) bool {
	return s.slackWebhook(ctx, workspaceID) != ""
}

// SetSlackWebhook stores (or with "" removes) the actor's workspace webhook.
func (s *Service) SetSlackWebhook(ctx context.Context, actor domain.User, url string) error {
	if s.aws == nil {
		return ErrAWSUnavailable
	}
	if actor.WorkspaceID == "" {
		return ErrNoWorkspace
	}
	url = strings.TrimSpace(url)
	name := s.slackParamName(actor.WorkspaceID)
	var err error
	if url == "" {
		err = s.aws.SSM.Delete(ctx, name)
		if errors.Is(err, awsx.ErrNotFound) {
			err = nil
		}
	} else {
		if !strings.HasPrefix(url, "https://hooks.slack.com/") {
			return errors.New("that is not a Slack incoming webhook URL")
		}
		err = s.aws.SSM.PutSecure(ctx, name, url, map[string]string{"platform": s.cfg.PlatformName, "stage": s.cfg.Stage, "workspace": actor.WorkspaceID})
	}
	if err != nil {
		return err
	}
	s.webhook.mu.Lock()
	if s.webhook.urls == nil {
		s.webhook.urls = map[string]webhookEntry{}
	}
	s.webhook.urls[actor.WorkspaceID] = webhookEntry{url: url, fetched: time.Now()}
	s.webhook.mu.Unlock()
	s.audit(ctx, actor, "notifications.slack", nil, map[string]any{"configured": url != ""})
	return nil
}

// TestSlack posts a hello to the actor's workspace webhook.
func (s *Service) TestSlack(ctx context.Context, actor domain.User) error {
	url := s.slackWebhook(ctx, actor.WorkspaceID)
	if url == "" {
		return ErrNotAttached
	}
	return notify.Send(ctx, url, notify.Test(s.cfg.ProductName, actor.Email))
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
	url := s.slackWebhook(ctx, app.WorkspaceID)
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
	parent := trace.SpanContextFromContext(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(trace.ContextWithSpanContext(context.Background(), parent), 10*time.Second)
		defer cancel()
		ctx, span := telemetry.Tracer().Start(ctx, "notify.slack", trace.WithAttributes(
			attribute.String("app.slug", app.Slug), attribute.Int("deployment.number", d.Number), attribute.String("notify.event", string(ev))))
		err := notify.Send(ctx, url, notify.Deployment(app, d, ev, reason, links))
		telemetry.End(span, err)
		if err != nil {
			s.log.Warn("slack notification failed", "app", app.Name, "deployment", d.Number, "err", err)
		}
	}()
}
