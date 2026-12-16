package deploy

import (
	"airstrip/api/internal/store"
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/stacktemplate"
)

type providerUsageStore interface {
	ObserveUsage(context.Context, domain.UsageEvent) error
	UsageCheckpoint(context.Context, string, time.Time) (time.Time, error)
	SaveUsageCheckpoint(context.Context, string, time.Time) error
	UnmeteredBuilds(context.Context) ([]domain.Deployment, error)
}

func (s *Service) RunUsageCollection(ctx context.Context) {
	if s.aws == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if err := s.CollectProviderUsage(ctx, time.Now()); err != nil {
			s.log.Error("provider usage collection", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) CollectProviderUsage(ctx context.Context, now time.Time) error {
	st, ok := s.store.(providerUsageStore)
	if !ok {
		return nil
	}
	var failures []error
	if inventory, ok := s.store.(interface {
		UnmeteredInventoryBuilds(context.Context) ([]store.UsageBuild, error)
	}); ok {
		builds, err := inventory.UnmeteredInventoryBuilds(ctx)
		if err != nil {
			return err
		}
		for _, b := range builds {
			result, err := s.aws.Build.Get(ctx, b.BuildID)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if result.Status == awsx.BuildInProgress {
				continue
			}
			err = s.observeBuild(ctx, domain.App{ID: b.AppID, WorkspaceID: b.WorkspaceID}, domain.Deployment{BuildID: b.BuildID, StartedAt: b.StartedAt}, result)
			if err != nil {
				failures = append(failures, err)
			}
		}
	} else {
		deps, err := st.UnmeteredBuilds(ctx)
		if err != nil {
			return err
		}
		for _, d := range deps {
			a, err := s.store.GetAppByID(ctx, d.AppID)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			result, err := s.aws.Build.Get(ctx, d.BuildID)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if result.Status != awsx.BuildInProgress {
				if err := s.observeBuild(ctx, a, d, result); err != nil {
					failures = append(failures, err)
				}
			}
		}
	}
	apps, err := s.store.ListApps(ctx, "")
	if inventory, ok := s.store.(interface {
		UsageInventory(context.Context) ([]domain.App, error)
	}); ok {
		apps, err = inventory.UsageInventory(ctx)
	}
	if err != nil {
		return err
	}
	end := now.UTC().Add(-5 * time.Minute).Truncate(time.Hour)
	for _, a := range apps {
		collectErr := func() error {
			if s.aws.Metrics == nil || s.aws.Egress == nil || s.cfg.CDNLogGroup == "" {
				return fmt.Errorf("provider reporting sources are not configured")
			}
			key := "provider/" + a.ID
			start, err := st.UsageCheckpoint(ctx, key, a.CreatedAt.UTC().Truncate(time.Hour))
			if err != nil {
				return err
			}
			// A reporting gap must be surfaced; never manufacture zero usage for data
			// outside the access-log retention period.
			if start.Before(now.Add(-14 * 24 * time.Hour)) {
				return fmt.Errorf("usage for app %s requires backfill beyond provider log retention", a.ID)
			}
			replayKey := ""
			if !start.Before(end) {
				replayKey = "replay/" + key + "/" + end.Format("2006-01-02")
				start, err = st.UsageCheckpoint(ctx, replayKey, maxTime(a.CreatedAt.UTC().Truncate(time.Hour), end.Add(-7*24*time.Hour)))
				if err != nil {
					return err
				}
				if !start.Before(end) {
					return nil
				}
			}
			until := minTime(start.UTC().Truncate(24*time.Hour).Add(24*time.Hour), end)
			observe := func(id, metric string, at time.Time, value float64) error {
				return st.ObserveUsage(ctx, domain.UsageEvent{ID: id, WorkspaceID: a.WorkspaceID, AppID: a.ID, Metric: metric, OccurredAt: at, Quantity: value})
			}
			runtimes := []domain.App{a}
			if inventory, ok := s.store.(interface {
				UsageRuntimes(context.Context, string, time.Time, time.Time) ([]domain.App, error)
			}); ok {
				var err error
				runtimes, err = inventory.UsageRuntimes(ctx, a.ID, start, until)
				if err != nil {
					return err
				}
			}
			for _, runtime := range runtimes {
				if runtime.Runtime.OrDefault() == domain.RuntimeServerless && s.aws.Metrics != nil {
					for _, kind := range s.functionKinds(runtime) {
						name := s.functionName(runtime, kind)
						dims := map[string]string{"FunctionName": name}
						data, err := s.aws.Metrics.Series(ctx, []awsx.MetricQuery{{ID: "requests", Namespace: "AWS/Lambda", Metric: "Invocations", Stat: "Sum", Dimensions: dims}, {ID: "duration", Namespace: "AWS/Lambda", Metric: "Duration", Stat: "Sum", Dimensions: dims}}, start, until, 3600)
						if err != nil {
							return err
						}
						for id, points := range data {
							metric, scale := "function_requests", 1.0
							if id == "duration" {
								memory := max(1024, runtime.MemoryMB)
								switch kind {
								case "image":
									memory = 1536
								case "revalidation":
									memory = 256
								case "warmer":
									memory = 128
								}
								metric, scale = "function_gb_seconds", .001*float64(memory)/1024
								id = "gb_duration"
							}
							for _, p := range points {
								if err := observe("lambda/"+name+"/"+id+"/"+p.Time.UTC().Format(time.RFC3339), metric, p.Time, p.Value*scale); err != nil {
									return err
								}
							}
						}
					}
				}
			}
			storage := a.HasStorage
			for _, runtime := range runtimes {
				storage = storage || runtime.HasStorage
			}
			if storage && s.aws.Metrics != nil {
				bucket := stacktemplate.BucketName(s.cfg.PlatformName, a.Slug, s.cfg.AWSAccountID)
				data, err := s.aws.Metrics.Series(ctx, []awsx.MetricQuery{{ID: "storage", Namespace: "AWS/S3", Metric: "BucketSizeBytes", Stat: "Average", Dimensions: map[string]string{"BucketName": bucket, "StorageType": "StandardStorage"}}}, start.Truncate(24*time.Hour), until.Truncate(24*time.Hour), 86400)
				if err != nil {
					return err
				}
				for _, p := range data["storage"] {
					if err := observe("s3/"+bucket+"/"+p.Time.UTC().Format("2006-01-02"), "storage_byte_seconds", p.Time, p.Value*86400); err != nil {
						return err
					}
				}
			}
			if s.cfg.CDNLogGroup != "" && s.aws.Egress != nil {
				hosts := []store.UsageHostname{{Hostname: s.hostname(a), From: start, To: until}}
				if history, ok := s.store.(interface {
					UsageHostnames(context.Context, string, time.Time, time.Time) ([]store.UsageHostname, error)
				}); ok {
					extra, err := history.UsageHostnames(ctx, a.ID, start, until)
					if err != nil {
						return err
					}
					hosts = append(hosts, extra...)
				}
				for _, host := range hosts {
					// CloudWatch timestamps ingestion. Attribute by the request's
					// date/time and the hostname ownership interval instead.
					stamp := "2006-01-02T15:04:05.000000000Z"
					query := "filter `x-host-header` = " + strconv.Quote(host.Hostname) +
						" | fields concat(date, 'T', time, '.000000000Z') as requestTime, substr(time, 0, 2) as requestHour" +
						" | filter requestTime >= " + strconv.Quote(host.From.UTC().Format(stamp)) + " and requestTime < " + strconv.Quote(host.To.UTC().Format(stamp)) +
						" | stats sum(`sc-bytes`) as bytes by date, requestHour"
					rows, err := s.aws.Egress.Query(ctx, s.cfg.CDNLogGroup, query, host.From, now, 1000)
					if err != nil {
						return err
					}
					for _, row := range rows {
						hour, err := time.Parse(time.RFC3339, row["date"]+"T"+row["requestHour"]+":00:00Z")
						if err != nil {
							return fmt.Errorf("invalid CDN request-hour observation: %w", err)
						}
						left, right := maxTime(hour, host.From), minTime(hour.Add(time.Hour), host.To)
						if !left.Before(right) {
							return fmt.Errorf("CDN usage outside hostname ownership interval")
						}
						bytes, err := strconv.ParseFloat(row["bytes"], 64)
						if err != nil {
							return err
						}
						if err := observe("cdn/v2/"+a.ID+"/"+host.Hostname+"/"+left.Format(time.RFC3339Nano)+"/"+right.Format(time.RFC3339Nano), "transfer_bytes", left, bytes); err != nil {
							return err
						}
					}
				}
			}
			if err := st.SaveUsageCheckpoint(ctx, key, until); err != nil {
				return err
			}
			if replayKey != "" {
				return st.SaveUsageCheckpoint(ctx, replayKey, until)
			}
			return nil
		}()
		if collectErr != nil {
			failures = append(failures, fmt.Errorf("app %s usage: %w", a.ID, collectErr))
		}
	}
	return errors.Join(failures...)
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func (s *Service) observeBuild(ctx context.Context, a domain.App, d domain.Deployment, result awsx.BuildResult) error {
	st, ok := s.store.(providerUsageStore)
	if !ok {
		return nil
	}
	var seconds float64
	for _, p := range result.Phases {
		if p.Name != "QUEUED" {
			seconds += float64(p.Seconds)
		}
	}
	return st.ObserveUsage(ctx, domain.UsageEvent{ID: "build/" + d.BuildID, WorkspaceID: a.WorkspaceID, AppID: a.ID, Metric: "build_seconds", OccurredAt: d.StartedAt, Quantity: seconds})
}
