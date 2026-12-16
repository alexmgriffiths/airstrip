package billing

import (
	"context"
	"log/slog"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/telemetry"
)

// MeterStore is what the meter reads and writes.
type MeterStore interface {
	// ListApps returns every app when workspaceID is empty.
	ListApps(ctx context.Context, workspaceID string) ([]domain.App, error)
	RecordUsageInterval(ctx context.Context, workspaceID, appID string, interval time.Time, tier domain.AppTier, cpu int, hours float64) error
}

// Meter records task-hours: once an hour, every app whose stack exists
// with at least one always-on task gets replicas * 1.0 hours added to
// today's row for its tier and CPU size. Job apps have no always-on task
// and are not metered.
type Meter struct {
	Store MeterStore
	Log   *slog.Logger
	Now   func() time.Time // nil means time.Now
}

func (m *Meter) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Run advances durable compute cursors each minute. Restarts and replicas
// share the same cursor; a restart does not add an artificial hour.
func (m *Meter) Run(ctx context.Context) {
	for {
		if err := m.Tick(ctx); err != nil && m.Log != nil {
			m.Log.Error("usage meter", "err", err)
		}
		now := m.now()
		next := now.Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(next.Sub(now)):
		}
	}
}

// Tick uses the ledger in production, with the legacy interval interface
// retained for older stores and test fixtures.
func (m *Meter) Tick(ctx context.Context) (err error) {
	ctx, span := telemetry.Tracer().Start(ctx, "billing.meter")
	defer func() { telemetry.End(span, err) }()
	if ledger, ok := m.Store.(interface {
		MeterResources(context.Context, time.Time) error
	}); ok {
		return ledger.MeterResources(ctx, m.now())
	}
	apps, err := m.Store.ListApps(ctx, "")
	if err != nil {
		return err
	}
	day := m.now().UTC().Truncate(time.Hour).Add(-time.Hour)
	for _, app := range apps {
		if !app.CreatedAt.IsZero() && !app.CreatedAt.Before(day.Add(time.Hour)) {
			continue
		}
		if KeptWarm(app) {
			// A reliable serverless app keeps one copy warm around the
			// clock: one hour at the serverless price (CPU size 0).
			if err := m.Store.RecordUsageInterval(ctx, app.WorkspaceID, app.ID, day, domain.TierReliable, ServerlessCPU, 1); err != nil && m.Log != nil {
				m.Log.Error("record usage", "app", app.Name, "err", err)
			}
			continue
		}
		if !Running(app) {
			continue
		}
		tier := app.Tier
		if !tier.Valid() {
			tier = domain.TierStandard
		}
		if err := m.Store.RecordUsageInterval(ctx, app.WorkspaceID, app.ID, day, tier, app.CPU, float64(app.Replicas)); err != nil {
			if m.Log != nil {
				m.Log.Error("record usage", "app", app.Name, "err", err)
			}
			continue
		}
	}
	return nil
}

// Running reports whether an app has always-on tasks to meter: its stack
// exists (status active), it is a container web app, and it asks for at
// least one replica. Zero replicas is how an app is switched off. Static
// sites and serverless apps run nothing between requests and are not
// metered by the hour.
func Running(app domain.App) bool {
	if app.Status != domain.AppStatusActive || app.Replicas <= 0 || app.Runtime.OrDefault() != domain.RuntimeContainer {
		return false
	}
	return app.Kind == "" || app.Kind == domain.AppKindWeb
}

// ServerlessCPU is the CPU size a serverless app's usage row carries: none.
const ServerlessCPU = 0

// KeptWarm reports whether a serverless app pays for a warm copy: the
// reliable tier, live, not paused.
func KeptWarm(app domain.App) bool {
	return app.Runtime.OrDefault() == domain.RuntimeServerless && app.Tier == domain.TierReliable && app.Status == domain.AppStatusActive && app.Replicas > 0
}
