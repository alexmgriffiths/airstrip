// Package dbguard watches the shared Postgres instance and steps in when one
// app's database is hurting it. Every app database comes with fixed limits
// that Postgres enforces on its own (provision.DefaultLimits); the guard
// covers what those cannot: an app that stays inside its limits but keeps
// the CPU or the disk busy for minutes at a time, and a database that
// outgrows the storage it comes with.
//
// The rungs, in order: a notice (the owner is told, nothing changes), a
// cooldown (one connection for an hour), a suspension (no connections for a
// day). Every rung expires on its own, and a workspace admin can end one
// early with Resume, once a day per app: nothing here needs the platform
// operator. Separately, a database at its storage cap turns read-only until
// it shrinks. Every step lands in the audit log and in Slack, with the same
// plain-English reason the owner sees in the UI.
package dbguard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/notify"
	"airstrip/api/internal/provision"
	"airstrip/api/internal/telemetry"
)

// Thresholds. Shares are fractions of the whole instance over one tick.
const (
	noticeActiveShare   = 0.25
	noticeIOShare       = 0.60
	noticeTicks         = 4
	noticeEvery         = 10 * time.Minute // at most one notice per app in this window
	noticeWindow        = time.Hour        // the third notice in this window is a cooldown
	noticesForCooldown  = 3
	cooldownActiveShare = 0.40
	cooldownIOShare     = 0.80
	cooldownTicks       = 10
	cooldownFor         = time.Hour
	// suspendFor is how long a suspension lasts before it lifts on its own,
	// the same way a cooldown does. Nobody has to be asked to end it.
	suspendFor = 24 * time.Hour
	// ResumeEvery is how often one app may resume its own database by hand.
	ResumeEvery         = 24 * time.Hour
	cooldownWindow      = 24 * time.Hour // the third cooldown in this window is a suspension
	cooldownsForSuspend = 3
	cooldownConnections = 1
	sizeWarnShare       = 0.80
	sizeWarnEvery       = 24 * time.Hour
	minIOBlocks         = 1000 // ignore the disk share on a quiet tick
	incidentRetention   = 7 * 24 * time.Hour
	pruneEvery          = time.Hour
	longestQueryChars   = 200
)

// Provisioner is what the guard pulls on the instance.
type Provisioner interface {
	Stats(ctx context.Context) (provision.Stats, error)
	SetConnectionLimit(ctx context.Context, app string, n int) error
	SetReadOnly(ctx context.Context, app string, on bool) error
	TerminateBackends(ctx context.Context, app string) error
	EnsureLimits(ctx context.Context, app string, tier domain.AppTier) error
}

// Store is the persistence the guard needs; *store.Store satisfies it.
type Store interface {
	ListApps(ctx context.Context, ownerID string) ([]domain.App, error)
	SetAppDBState(ctx context.Context, id, state string, until *time.Time, reason string) error
	SetAppDBReadOnly(ctx context.Context, id string, on bool) error
	SetAppDBSize(ctx context.Context, id string, bytes int64, at time.Time) error
	AddDBIncident(ctx context.Context, appID, kind string, detail map[string]any) error
	CountDBIncidents(ctx context.Context, appID, kind string, since time.Time) (int, error)
	LastDBIncident(ctx context.Context, appID, kind string) (time.Time, error)
	PruneDBIncidents(ctx context.Context, olderThan time.Duration) error
	Audit(ctx context.Context, ev domain.AuditEvent) error
}

// Webhooks hands out a workspace's Slack webhook; the deploy service
// implements it. nil means no Slack.
type Webhooks interface {
	SlackWebhook(ctx context.Context, workspaceID string) string
}

type Config struct {
	VCPUs     int              // cores on the instance; CPU shares are read against it
	Limits    provision.Limits // what every database comes with
	PublicURL string           // the control plane's origin, for links
}

// System is the actor for what the guard does on its own.
var System = domain.User{Email: "system"}

type Guard struct {
	db    Provisioner
	store Store
	hooks Webhooks
	cfg   Config
	log   *slog.Logger
	now   func() time.Time
	send  func(ctx context.Context, url string, m notify.Message) error
	every time.Duration // how often Tick runs; phrases the durations in reasons

	mu        sync.Mutex
	prev      *provision.Stats
	streaks   map[string]*streak
	snap      Snapshot
	lastPrune time.Time
}

// streak counts consecutive ticks over a threshold for one app.
type streak struct {
	notice, cooldown, backends int
}

func New(db Provisioner, st Store, hooks Webhooks, cfg Config, log *slog.Logger) *Guard {
	if cfg.VCPUs <= 0 {
		cfg.VCPUs = 2
	}
	if cfg.Limits.Connections == 0 {
		cfg.Limits = provision.DefaultLimits
	}
	if log == nil {
		log = slog.Default()
	}
	return &Guard{db: db, store: st, hooks: hooks, cfg: cfg, log: log, now: time.Now, send: notify.Send, every: 30 * time.Second, streaks: map[string]*streak{}}
}

// Run ticks until ctx ends. The first reading only seeds the counters.
func (g *Guard) Run(ctx context.Context, every time.Duration) {
	g.every = every
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := g.Tick(ctx); err != nil && ctx.Err() == nil {
			g.log.Warn("database guard", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// --- snapshot for the admin page ---------------------------------------------

// Snapshot is what the last tick saw.
type Snapshot struct {
	SampledAt      time.Time
	MaxConnections int
	Backends       int
	TotalSizeBytes int64
	Apps           []AppReading
}

type AppReading struct {
	Name         string
	Slug         string
	WorkspaceID  string
	OwnerEmail   string
	Backends     int
	Limit        int
	ActiveShare  float64
	SizeBytes    int64
	State        domain.DBState
	ReadOnly     bool
	Until        *time.Time
	Incidents24h int
}

// Snapshot returns the last tick's reading; SampledAt is zero before the first.
func (g *Guard) Snapshot() Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.snap
	out.Apps = append([]AppReading(nil), g.snap.Apps...)
	return out
}

// Limits is the standard tier's database limits: the session defaults the
// platform applies plus the standard connection cap and storage. The
// operator page shows it as the baseline.
func (g *Guard) Limits() provision.Limits { return g.LimitsFor(domain.TierStandard) }

// LimitsFor is what one app's database comes with, derived from its tier.
func (g *Guard) LimitsFor(tier domain.AppTier) provision.Limits {
	l := g.cfg.Limits
	t := domain.LimitsFor(tier)
	l.Connections, l.StorageGB = t.DBConnections, t.DBStorageGB
	return l
}

// --- one tick ----------------------------------------------------------------

// reading is what one tick computed for one app.
type reading struct {
	measured    bool // the database exists on the instance
	backends    int
	size        int64
	activeShare float64 // of the instance's CPU, over the last tick
	ioShare     float64 // of the instance's disk reads, over the last tick
	longest     string
	longestFor  time.Duration
}

// Tick reads the instance once and moves every app through the rungs.
func (g *Guard) Tick(ctx context.Context) (err error) {
	ctx, span := telemetry.Tracer().Start(ctx, "dbguard.tick")
	defer func() { telemetry.End(span, err) }()
	st, err := g.db.Stats(ctx)
	if err != nil {
		return err
	}
	if st.SampledAt.IsZero() {
		st.SampledAt = g.now()
	}
	apps, err := g.store.ListApps(ctx, "")
	if err != nil {
		return err
	}

	g.mu.Lock()
	prev := g.prev
	g.prev = &st
	g.mu.Unlock()

	byApp := map[string]provision.DBStats{}
	for _, d := range st.Databases {
		byApp[d.App] = d
	}
	prevByApp := map[string]provision.DBStats{}
	var dtMS float64
	var totalIO int64
	if prev != nil {
		for _, d := range prev.Databases {
			prevByApp[d.App] = d
		}
		dtMS = float64(st.SampledAt.Sub(prev.SampledAt).Milliseconds())
		totalIO = st.TotalBlksRead - prev.TotalBlksRead
	}

	snap := Snapshot{SampledAt: st.SampledAt, MaxConnections: st.MaxConnections, Backends: st.Backends, TotalSizeBytes: st.TotalSizeBytes}
	live := map[string]bool{}
	for i := range apps {
		app := &apps[i]
		if !app.HasDatabase || app.Status == domain.AppStatusDeleting {
			continue
		}
		live[app.Slug] = true
		var r reading
		if d, ok := byApp[app.Slug]; ok {
			r = reading{measured: true, backends: d.Backends, size: d.SizeBytes, longest: d.LongestQuery, longestFor: d.LongestQueryFor}
			if pd, ok := prevByApp[app.Slug]; ok && dtMS > 0 {
				if da := d.ActiveTimeMS - pd.ActiveTimeMS; da >= 0 {
					r.activeShare = da / (dtMS * float64(g.cfg.VCPUs))
				}
				if dio := d.BlksRead - pd.BlksRead; dio >= 0 && totalIO >= minIOBlocks {
					r.ioShare = float64(dio) / float64(totalIO)
				}
			}
		}
		if err := g.evaluate(ctx, app, r); err != nil {
			g.log.Warn("database guard", "app", app.Name, "err", err)
		}
		n, _ := g.store.CountDBIncidents(ctx, app.ID, "", g.now().Add(-24*time.Hour))
		snap.Apps = append(snap.Apps, AppReading{
			Name: app.Name, Slug: app.Slug, WorkspaceID: app.WorkspaceID, OwnerEmail: app.OwnerEmail, Backends: r.backends, Limit: g.LimitsFor(app.Tier).Connections,
			ActiveShare: r.activeShare, SizeBytes: app.DBSizeBytes, State: app.DBState, ReadOnly: app.DBReadOnly,
			Until: app.DBStateUntil, Incidents24h: n,
		})
	}

	g.mu.Lock()
	for name := range g.streaks {
		if !live[name] {
			delete(g.streaks, name)
		}
	}
	g.snap = snap
	prune := g.now().Sub(g.lastPrune) >= pruneEvery
	if prune {
		g.lastPrune = g.now()
	}
	g.mu.Unlock()
	if prune {
		if err := g.store.PruneDBIncidents(ctx, incidentRetention); err != nil {
			g.log.Warn("database guard: prune incidents", "err", err)
		}
	}
	return nil
}

func (g *Guard) streak(app string) *streak {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.streaks[app]
	if !ok {
		s = &streak{}
		g.streaks[app] = s
	}
	return s
}

func bump(n int, over bool) int {
	if over {
		return n + 1
	}
	return 0
}

// evaluate applies one reading to one app: expired timers, the storage
// cap, then the rungs from the highest down. It updates app in place so
// the snapshot reflects what it did.
func (g *Guard) evaluate(ctx context.Context, app *domain.App, r reading) error {
	now := g.now()
	if app.DBState == "" {
		app.DBState = domain.DBStateOK
	}
	if r.measured {
		if err := g.store.SetAppDBSize(ctx, app.ID, r.size, now); err != nil {
			return err
		}
		app.DBSizeBytes, app.DBMeasuredAt = r.size, &now
	}

	limits := g.LimitsFor(app.Tier)
	sk := g.streak(app.Slug)
	g.mu.Lock()
	sk.notice = bump(sk.notice, r.measured && (r.activeShare >= noticeActiveShare || r.ioShare >= noticeIOShare))
	sk.cooldown = bump(sk.cooldown, r.measured && (r.activeShare >= cooldownActiveShare || r.ioShare >= cooldownIOShare))
	sk.backends = bump(sk.backends, r.measured && r.backends >= limits.Connections)
	s := *sk
	g.mu.Unlock()

	// Timers.
	if app.DBStateUntil != nil && !now.Before(*app.DBStateUntil) {
		switch app.DBState {
		case domain.DBStateCooldown, domain.DBStateSuspended:
			if err := g.lift(ctx, System, app, "timer"); err != nil {
				return err
			}
		case domain.DBStateNotice:
			if err := g.setState(ctx, app, domain.DBStateOK, nil, ""); err != nil {
				return err
			}
		}
	}

	// The storage cap, independent of the rungs.
	if r.measured {
		if err := g.checkSize(ctx, app, r.size, limits); err != nil {
			return err
		}
	}

	switch app.DBState {
	case domain.DBStateSuspended:
		return nil
	case domain.DBStateCooldown:
		return nil
	}
	if s.cooldown >= cooldownTicks {
		g.resetStreaks(app.Slug, false)
		return g.cooldown(ctx, app, cooldownReason(g.tickSpan(cooldownTicks), r, now.Add(cooldownFor)), detailFor(r))
	}
	if s.notice >= noticeTicks || s.backends >= noticeTicks {
		n, err := g.store.CountDBIncidents(ctx, app.ID, "notice", now.Add(-noticeEvery))
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		g.resetStreaks(app.Slug, true)
		return g.notice(ctx, app, r, s.backends >= noticeTicks, limits)
	}
	return nil
}

// resetStreaks clears every streak (after a cooldown or a lift); with
// noticeOnly it leaves the cooldown streak counting, so a notice at tick 4
// does not push a cooldown out from tick 10 to tick 14.
func (g *Guard) resetStreaks(app string, noticeOnly bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s, ok := g.streaks[app]; ok {
		if noticeOnly {
			s.notice, s.backends = 0, 0
			return
		}
		*s = streak{}
	}
}

// tickSpan is how long n consecutive ticks cover, for the wording.
func (g *Guard) tickSpan(n int) time.Duration { return time.Duration(n) * g.every }

func detailFor(r reading) map[string]any {
	d := map[string]any{"activeShare": round2(r.activeShare), "ioShare": round2(r.ioShare), "backends": r.backends}
	if r.longest != "" {
		d["longestQuery"] = r.longest
		d["longestQueryMs"] = r.longestFor.Milliseconds()
	}
	return d
}

func round2(f float64) float64 { return float64(int(f*100+0.5)) / 100 }

// --- the rungs ---------------------------------------------------------------

func (g *Guard) notice(ctx context.Context, app *domain.App, r reading, connections bool, limits provision.Limits) error {
	now := g.now()
	until := now.Add(noticeEvery)
	reason := noticeReason(g.tickSpan(noticeTicks), r, connections, limits.Connections)
	if err := g.setState(ctx, app, domain.DBStateNotice, &until, reason); err != nil {
		return err
	}
	detail := detailFor(r)
	detail["reason"] = reason
	if err := g.store.AddDBIncident(ctx, app.ID, "notice", detail); err != nil {
		return err
	}
	g.audit(ctx, System, "db.notice", *app, detail)
	g.slack(ctx, *app, notify.DBNotice, reason)

	n, err := g.store.CountDBIncidents(ctx, app.ID, "notice", now.Add(-noticeWindow))
	if err != nil {
		return err
	}
	if n >= noticesForCooldown {
		g.resetStreaks(app.Slug, false)
		return g.cooldown(ctx, app, thirdNoticeReason(r, now.Add(cooldownFor)), detail)
	}
	return nil
}

// cooldown gives the database one connection for an hour. The third one in
// a day is a suspension instead.
func (g *Guard) cooldown(ctx context.Context, app *domain.App, reason string, detail map[string]any) error {
	now := g.now()
	n, err := g.store.CountDBIncidents(ctx, app.ID, "cooldown", now.Add(-cooldownWindow))
	if err != nil {
		return err
	}
	if n >= cooldownsForSuspend-1 {
		return g.suspend(ctx, System, app, suspendedReason(now.Add(suspendFor), true), detail)
	}
	if err := g.db.SetConnectionLimit(ctx, app.Slug, cooldownConnections); err != nil {
		return err
	}
	if err := g.db.TerminateBackends(ctx, app.Slug); err != nil {
		g.log.Warn("database guard: terminate backends", "app", app.Name, "err", err)
	}
	until := now.Add(cooldownFor)
	if err := g.setState(ctx, app, domain.DBStateCooldown, &until, reason); err != nil {
		return err
	}
	if detail == nil {
		detail = map[string]any{}
	}
	detail["reason"] = reason
	detail["until"] = until.UTC().Format(time.RFC3339)
	if err := g.store.AddDBIncident(ctx, app.ID, "cooldown", detail); err != nil {
		return err
	}
	g.audit(ctx, System, "db.cooldown", *app, detail)
	g.slack(ctx, *app, notify.DBCooldown, reason)
	return nil
}

func (g *Guard) suspend(ctx context.Context, actor domain.User, app *domain.App, reason string, detail map[string]any) error {
	if err := g.db.SetConnectionLimit(ctx, app.Slug, 0); err != nil {
		return err
	}
	if err := g.db.TerminateBackends(ctx, app.Slug); err != nil {
		g.log.Warn("database guard: terminate backends", "app", app.Name, "err", err)
	}
	// A suspension expires like a cooldown does: the database comes back on
	// its own after a day, and the owner can bring it back sooner.
	until := g.now().Add(suspendFor)
	if err := g.setState(ctx, app, domain.DBStateSuspended, &until, reason); err != nil {
		return err
	}
	if detail == nil {
		detail = map[string]any{}
	}
	detail["reason"] = reason
	detail["until"] = until.UTC().Format(time.RFC3339)
	if err := g.store.AddDBIncident(ctx, app.ID, "suspended", detail); err != nil {
		return err
	}
	g.audit(ctx, actor, "db.suspend", *app, detail)
	g.slack(ctx, *app, notify.DBSuspended, reason)
	return nil
}

// lift restores the standard limits. by is "timer" or the admin's email.
func (g *Guard) lift(ctx context.Context, actor domain.User, app *domain.App, by string) error {
	if err := g.db.EnsureLimits(ctx, app.Slug, app.Tier); err != nil {
		return err
	}
	from := app.DBState
	if err := g.setState(ctx, app, domain.DBStateOK, nil, ""); err != nil {
		return err
	}
	g.resetStreaks(app.Slug, false)
	g.audit(ctx, actor, "db.lift", *app, map[string]any{"by": by, "from": string(from)})
	return nil
}

// checkSize turns the role read-only at the cap, back on below it, and
// warns once a day from 80%.
func (g *Guard) checkSize(ctx context.Context, app *domain.App, size int64, limits provision.Limits) error {
	capBytes := int64(limits.StorageGB) << 30
	if capBytes <= 0 {
		return nil
	}
	switch {
	case size >= capBytes && !app.DBReadOnly:
		if err := g.db.SetReadOnly(ctx, app.Slug, true); err != nil {
			return err
		}
		if err := g.db.TerminateBackends(ctx, app.Slug); err != nil {
			g.log.Warn("database guard: terminate backends", "app", app.Name, "err", err)
		}
		if err := g.store.SetAppDBReadOnly(ctx, app.ID, true); err != nil {
			return err
		}
		app.DBReadOnly = true
		reason := ReadOnlyReason(size, limits.StorageGB)
		detail := map[string]any{"sizeBytes": size, "capBytes": capBytes, "reason": reason}
		if err := g.store.AddDBIncident(ctx, app.ID, "read_only", detail); err != nil {
			return err
		}
		g.audit(ctx, System, "db.readonly", *app, detail)
		g.slack(ctx, *app, notify.DBReadOnly, reason)
	case size < capBytes && app.DBReadOnly:
		if err := g.db.SetReadOnly(ctx, app.Slug, false); err != nil {
			return err
		}
		if err := g.store.SetAppDBReadOnly(ctx, app.ID, false); err != nil {
			return err
		}
		app.DBReadOnly = false
		g.audit(ctx, System, "db.writable", *app, map[string]any{"sizeBytes": size, "capBytes": capBytes})
	case size >= int64(float64(capBytes)*sizeWarnShare) && !app.DBReadOnly:
		n, err := g.store.CountDBIncidents(ctx, app.ID, "size_warning", g.now().Add(-sizeWarnEvery))
		if err != nil || n > 0 {
			return err
		}
		reason := SizeWarningReason(size, limits.StorageGB)
		detail := map[string]any{"sizeBytes": size, "capBytes": capBytes, "reason": reason}
		if err := g.store.AddDBIncident(ctx, app.ID, "size_warning", detail); err != nil {
			return err
		}
		g.audit(ctx, System, "db.size_warning", *app, detail)
		g.slack(ctx, *app, notify.DBSizeWarning, reason)
	}
	return nil
}

// --- admin actions -----------------------------------------------------------

// Lift restores the standard limits now, whatever rung the database is on.
func (g *Guard) Lift(ctx context.Context, actor domain.User, app domain.App) error {
	return g.lift(ctx, actor, &app, actor.Email)
}

// Cooldown gives the database one connection for an hour, by hand.
func (g *Guard) Cooldown(ctx context.Context, actor domain.User, app domain.App) error {
	now := g.now()
	if err := g.db.SetConnectionLimit(ctx, app.Slug, cooldownConnections); err != nil {
		return err
	}
	if err := g.db.TerminateBackends(ctx, app.Slug); err != nil {
		g.log.Warn("database guard: terminate backends", "app", app.Name, "err", err)
	}
	until := now.Add(cooldownFor)
	reason := manualCooldownReason(until)
	if err := g.setState(ctx, &app, domain.DBStateCooldown, &until, reason); err != nil {
		return err
	}
	g.resetStreaks(app.Slug, false)
	detail := map[string]any{"reason": reason, "until": until.UTC().Format(time.RFC3339), "by": actor.Email}
	if err := g.store.AddDBIncident(ctx, app.ID, "cooldown", detail); err != nil {
		return err
	}
	g.audit(ctx, actor, "db.cooldown", app, detail)
	g.slack(ctx, app, notify.DBCooldown, reason)
	return nil
}

// Suspend closes the database. It lifts on its own after a day, and the
// workspace can resume it sooner (see Resume).
func (g *Guard) Suspend(ctx context.Context, actor domain.User, app domain.App) error {
	g.resetStreaks(app.Slug, false)
	return g.suspend(ctx, actor, &app, suspendedReason(g.now().Add(suspendFor), false), map[string]any{"by": actor.Email})
}

// --- self-serve recovery -----------------------------------------------------

// ErrNotHeld means the database is running normally, so there is nothing
// to resume.
var ErrNotHeld = errors.New("the database is not cooling down or suspended")

// TooSoonError is a resume inside the window since the last one. RetryAt is
// when the app may resume again.
type TooSoonError struct{ RetryAt time.Time }

func (e *TooSoonError) Error() string {
	return fmt.Sprintf("this database was already resumed in the last %s; it can be resumed again after %s", fmtSpan(ResumeEvery), fmtUntil(e.RetryAt))
}

// Resume lifts a cooldown or a suspension on the workspace's own say-so,
// once every ResumeEvery per app. It is the self-serve half of the guard:
// the rungs stop an app hurting the instance, this is how the workspace
// gets its database back without asking anyone.
func (g *Guard) Resume(ctx context.Context, actor domain.User, app domain.App) error {
	switch app.DBState {
	case domain.DBStateCooldown, domain.DBStateSuspended:
	default:
		return ErrNotHeld
	}
	since := g.now().Add(-ResumeEvery)
	n, err := g.store.CountDBIncidents(ctx, app.ID, "resume", since)
	if err != nil {
		return err
	}
	if n > 0 {
		at, err := g.store.LastDBIncident(ctx, app.ID, "resume")
		if err != nil {
			return err
		}
		return &TooSoonError{RetryAt: at.Add(ResumeEvery)}
	}
	from := app.DBState
	detail := map[string]any{"by": actor.Email, "from": string(from)}
	if err := g.store.AddDBIncident(ctx, app.ID, "resume", detail); err != nil {
		return err
	}
	if err := g.db.EnsureLimits(ctx, app.Slug, app.Tier); err != nil {
		return err
	}
	if err := g.setState(ctx, &app, domain.DBStateOK, nil, ""); err != nil {
		return err
	}
	g.resetStreaks(app.Slug, false)
	g.audit(ctx, actor, "db.resume", app, detail)
	return nil
}

// --- plumbing ----------------------------------------------------------------

func (g *Guard) setState(ctx context.Context, app *domain.App, state domain.DBState, until *time.Time, reason string) error {
	if err := g.store.SetAppDBState(ctx, app.ID, string(state), until, reason); err != nil {
		return err
	}
	app.DBState, app.DBStateUntil, app.DBStateReason = state, until, reason
	return nil
}

func (g *Guard) audit(ctx context.Context, actor domain.User, action string, app domain.App, detail map[string]any) {
	ev := domain.AuditEvent{WorkspaceID: app.WorkspaceID, ActorID: actor.ID, ActorEmail: actor.Email, Action: action, AppID: app.ID, AppName: app.Name, Detail: detail}
	telemetry.CountDBGuardIncident(ctx, strings.TrimPrefix(action, "db."))
	if ev.ActorEmail == "" {
		ev.ActorEmail = System.Email
	}
	if err := g.store.Audit(ctx, ev); err != nil {
		g.log.Error("audit write failed", "err", err, "action", action)
	}
}

// slack posts the card in the background; a Slack outage never holds up a tick.
func (g *Guard) slack(ctx context.Context, app domain.App, ev notify.DatabaseEvent, reason string) {
	if g.hooks == nil {
		return
	}
	url := g.hooks.SlackWebhook(ctx, app.WorkspaceID)
	if url == "" {
		return
	}
	msg := notify.Database(app.Name, ev, reason, g.DatabaseTabURL(app))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := g.send(ctx, url, msg); err != nil {
			g.log.Warn("slack notification failed", "app", app.Name, "event", string(ev), "err", err)
		}
	}()
}

// DatabaseTabURL is where the owner sees the state and the reason.
func (g *Guard) DatabaseTabURL(app domain.App) string {
	return strings.TrimRight(g.cfg.PublicURL, "/") + "/apps/" + app.Name + "/database"
}

// --- wording -----------------------------------------------------------------
//
// Everything below is what an app's owner reads. It describes the app, the
// database server and what the database comes with; never another app.

const queryHint = "look for a query without an index or a join without a condition"
const ioHint = "look for a query that reads a whole table, or add an index on the column it filters by"

func noticeReason(span time.Duration, r reading, connections bool, limit int) string {
	var b strings.Builder
	switch {
	case connections:
		fmt.Fprintf(&b, "Heads up: the app has used all %d connections its database comes with for the last %s. A pool sized above that, or one that never returns connections, is the usual cause; set the pool to %d or fewer and make sure every connection is released.", limit, fmtSpan(span), max(limit-2, 1))
	case r.ioShare >= noticeIOShare && r.activeShare < noticeActiveShare:
		fmt.Fprintf(&b, "Heads up: the app has done %d%% of the database server's disk reads for the last %s.", pct(r.ioShare), fmtSpan(span))
		b.WriteString(longest(r, " The longest statement is %s (%s); "+ioHint+"."))
	default:
		fmt.Fprintf(&b, "Heads up: the app has used %d%% of the database server's CPU for the last %s.", pct(r.activeShare), fmtSpan(span))
		b.WriteString(longest(r, " The longest statement is %s (%s); "+queryHint+"."))
	}
	b.WriteString(" If this keeps up, the database cools down to one connection for an hour.")
	return b.String()
}

func cooldownReason(span time.Duration, r reading, until time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Cooling down until %s. ", fmtUntil(until))
	if r.ioShare >= cooldownIOShare && r.activeShare < cooldownActiveShare {
		fmt.Fprintf(&b, "The app did %d%% of the database server's disk reads for %s, so it has one connection until then.", pct(r.ioShare), fmtSpan(span))
		b.WriteString(longest(r, " The longest statement was %s (%s); "+ioHint+", then push a fix."))
	} else {
		fmt.Fprintf(&b, "The app used %d%% of the database server's CPU for %s, so it has one connection until then.", pct(r.activeShare), fmtSpan(span))
		b.WriteString(longest(r, " The longest statement was %s (%s); "+queryHint+", then push a fix."))
	}
	if r.longest == "" {
		b.WriteString(" " + strings.ToUpper(queryHint[:1]) + queryHint[1:] + ", then push a fix.")
	}
	return b.String()
}

func thirdNoticeReason(r reading, until time.Time) string {
	s := fmt.Sprintf("Cooling down until %s. This is the third heads-up in an hour, so the app has one connection until then.", fmtUntil(until))
	s += longest(r, " The longest statement was %s (%s); "+queryHint+", then push a fix.")
	if r.longest == "" {
		s += " " + strings.ToUpper(queryHint[:1]) + queryHint[1:] + ", then push a fix."
	}
	return s
}

func manualCooldownReason(until time.Time) string {
	return fmt.Sprintf("Cooling down until %s: the database has one connection until then. Push a fix for whatever is running heavy queries. A workspace admin can end the cooldown sooner with Resume on the Database tab, once every 24 hours.", fmtUntil(until))
}

func suspendedReason(until time.Time, auto bool) string {
	s := fmt.Sprintf("The database is suspended: no connections until %s, when it lifts on its own.", fmtUntil(until))
	if auto {
		s += " It cooled down three times in 24 hours, so a heads-up and an hour at one connection were not enough."
	}
	return s + " Push a fix for whatever is running heavy queries. A workspace admin can bring it back sooner with Resume on the Database tab, once every 24 hours."
}

// ReadOnlyReason is the owner-facing text for a database at its cap.
func ReadOnlyReason(size int64, capGB int) string {
	return fmt.Sprintf("The database is read-only. It holds %s and comes with %d GB, so writes fail until it is under that. Remove data you no longer need: TRUNCATE or DROP frees space right away, a DELETE alone does not. The console on the Database tab can still run those, and writes come back on their own once the database is under the cap.", fmtBytes(size), capGB)
}

// SizeWarningReason is the owner-facing text at 80% of the cap.
func SizeWarningReason(size int64, capGB int) string {
	return fmt.Sprintf("The database holds %s of the %d GB it comes with. Remove data you no longer need before it fills up; at %d GB it turns read-only until it is under the cap again.", fmtBytes(size), capGB, capGB)
}

func longest(r reading, format string) string {
	if r.longest == "" {
		return ""
	}
	q := strings.Join(strings.Fields(r.longest), " ")
	if len(q) > longestQueryChars {
		q = q[:longestQueryChars] + "…"
	}
	return fmt.Sprintf(format, "`"+q+"`", fmtDuration(r.longestFor))
}

func pct(f float64) int { return int(f*100 + 0.5) }

func fmtUntil(t time.Time) string { return t.UTC().Format("15:04") + " UTC" }

func fmtSpan(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m <= 0:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case m == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", m)
	}
}

func fmtDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.0f s", d.Seconds())
	default:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
}

func fmtBytes(n int64) string {
	const gb = 1 << 30
	const mb = 1 << 20
	switch {
	case n >= gb:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/gb), ".0") + " GB"
	case n >= mb:
		return fmt.Sprintf("%d MB", n/mb)
	default:
		return fmt.Sprintf("%d KB", n>>10)
	}
}
