package dbguard

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/notify"
	"airstrip/api/internal/provision"
)

// --- fakes -------------------------------------------------------------------

type fakeProv struct {
	mu    sync.Mutex
	stats provision.Stats
	calls []string
}

func (p *fakeProv) Stats(context.Context) (provision.Stats, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats, nil
}
func (p *fakeProv) record(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, s)
}
func (p *fakeProv) SetConnectionLimit(_ context.Context, app string, n int) error {
	p.record("limit:" + app + ":" + itoa(n))
	return nil
}
func (p *fakeProv) SetReadOnly(_ context.Context, app string, on bool) error {
	if on {
		p.record("readonly:" + app + ":on")
	} else {
		p.record("readonly:" + app + ":off")
	}
	return nil
}
func (p *fakeProv) TerminateBackends(_ context.Context, app string) error {
	p.record("terminate:" + app)
	return nil
}
func (p *fakeProv) EnsureLimits(_ context.Context, app string, _ domain.AppTier) error {
	p.record("ensure:" + app)
	return nil
}
func (p *fakeProv) has(call string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.calls {
		if c == call {
			return true
		}
	}
	return false
}
func (p *fakeProv) count(call string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.calls {
		if c == call {
			n++
		}
	}
	return n
}

func itoa(n int) string { return strconv.Itoa(n) }

type incident struct {
	appID, kind string
	at          time.Time
	detail      map[string]any
}

type fakeStore struct {
	mu        sync.Mutex
	now       func() time.Time
	apps      map[string]*domain.App
	incidents []incident
	audits    []domain.AuditEvent
	pruned    int
}

func (s *fakeStore) ListApps(context.Context, string) ([]domain.App, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.App
	for _, a := range s.apps {
		out = append(out, *a)
	}
	return out, nil
}
func (s *fakeStore) SetAppDBState(_ context.Context, id, state string, until *time.Time, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.apps[id]
	a.DBState, a.DBStateUntil, a.DBStateReason = domain.DBState(state), until, reason
	return nil
}
func (s *fakeStore) SetAppDBReadOnly(_ context.Context, id string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apps[id].DBReadOnly = on
	return nil
}
func (s *fakeStore) SetAppDBSize(_ context.Context, id string, bytes int64, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apps[id].DBSizeBytes, s.apps[id].DBMeasuredAt = bytes, &at
	return nil
}
func (s *fakeStore) AddDBIncident(_ context.Context, appID, kind string, detail map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incidents = append(s.incidents, incident{appID, kind, s.now(), detail})
	return nil
}
func (s *fakeStore) CountDBIncidents(_ context.Context, appID, kind string, since time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, i := range s.incidents {
		if i.appID == appID && (kind == "" || i.kind == kind) && !i.at.Before(since) {
			n++
		}
	}
	return n, nil
}
func (s *fakeStore) LastDBIncident(_ context.Context, appID, kind string) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var at time.Time
	for _, i := range s.incidents {
		if i.appID == appID && i.kind == kind && i.at.After(at) {
			at = i.at
		}
	}
	return at, nil
}
func (s *fakeStore) PruneDBIncidents(context.Context, time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruned++
	return nil
}
func (s *fakeStore) Audit(_ context.Context, ev domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, ev)
	return nil
}
func (s *fakeStore) app(id string) domain.App {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.apps[id]
}
func (s *fakeStore) kinds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, i := range s.incidents {
		out = append(out, i.kind)
	}
	return out
}
func (s *fakeStore) lastAudit(action string) (domain.AuditEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.audits) - 1; i >= 0; i-- {
		if s.audits[i].Action == action {
			return s.audits[i], true
		}
	}
	return domain.AuditEvent{}, false
}
func (s *fakeStore) countAudit(action string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, a := range s.audits {
		if a.Action == action {
			n++
		}
	}
	return n
}

type fakeHooks struct{}

func (fakeHooks) SlackWebhook(context.Context, string) string {
	return "https://hooks.slack.com/services/x"
}

// --- harness -----------------------------------------------------------------

const (
	tick  = 30 * time.Second
	vcpus = 2
	gb    = int64(1) << 30
)

type harness struct {
	t     *testing.T
	g     *Guard
	prov  *fakeProv
	st    *fakeStore
	clock time.Time
	slack chan notify.Message
	// cumulative counters the fake instance reports
	activeMS float64
	appIO    int64
	totalIO  int64
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, clock: time.Date(2026, 9, 3, 14, 0, 0, 0, time.UTC), slack: make(chan notify.Message, 64)}
	h.prov = &fakeProv{}
	h.st = &fakeStore{now: func() time.Time { return h.clock }, apps: map[string]*domain.App{
		"a1": {ID: "a1", Name: "echo", Slug: "echo", WorkspaceID: "ws1", OwnerEmail: "sam@example.com", HasDatabase: true, Status: domain.AppStatusActive, DBState: domain.DBStateOK},
		"a2": {ID: "a2", Name: "static-site", Slug: "static-site", WorkspaceID: "ws1", OwnerEmail: "sam@example.com", Status: domain.AppStatusActive},
	}}
	h.g = New(h.prov, h.st, fakeHooks{}, Config{VCPUs: vcpus, Limits: provision.DefaultLimits, PublicURL: "https://airstrip.airstrip.test"}, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
	h.g.now = func() time.Time { return h.clock }
	h.g.send = func(_ context.Context, _ string, m notify.Message) error { h.slack <- m; return nil }
	// Seed the counters; the first reading only establishes the baseline.
	h.tick(0, 0, 1, 100<<20)
	return h
}

// tick advances the clock one interval, reports the app's share of the
// instance over it, and runs the guard once.
func (h *harness) tick(activeShare, ioShare float64, backends int, size int64) {
	h.t.Helper()
	h.tickAfter(tick, activeShare, ioShare, backends, size)
}

func (h *harness) tickAfter(d time.Duration, activeShare, ioShare float64, backends int, size int64) {
	h.t.Helper()
	h.clock = h.clock.Add(d)
	h.activeMS += activeShare * float64(d.Milliseconds()) * vcpus
	h.totalIO += 10000
	h.appIO += int64(ioShare * 10000)
	h.prov.mu.Lock()
	h.prov.stats = provision.Stats{
		SampledAt: h.clock, MaxConnections: 100, Backends: backends + 3, TotalBlksRead: h.totalIO, TotalSizeBytes: size + 50<<20,
		Databases: []provision.DBStats{{Name: "app_echo", App: "echo", Backends: backends, ActiveTimeMS: h.activeMS, BlksRead: h.appIO, SizeBytes: size, LongestQuery: "SELECT * FROM orders o, items i", LongestQueryFor: 12 * time.Second}},
	}
	h.prov.mu.Unlock()
	if err := h.g.Tick(context.Background()); err != nil {
		h.t.Fatalf("tick: %v", err)
	}
}

func (h *harness) ticks(n int, activeShare, ioShare float64, backends int, size int64) {
	h.t.Helper()
	for i := 0; i < n; i++ {
		h.tick(activeShare, ioShare, backends, size)
	}
}

func (h *harness) echo() domain.App { return h.st.app("a1") }

// wantSlack waits for a card mentioning contains. Cards are posted from their
// own goroutines, so two rungs firing close together can arrive in either
// order; anything that does not match is skipped rather than failing.
func (h *harness) wantSlack(contains string) {
	h.t.Helper()
	deadline := time.After(2 * time.Second)
	var seen []string
	for {
		select {
		case m := <-h.slack:
			if strings.Contains(m.Text, contains) {
				return
			}
			seen = append(seen, m.Text)
		case <-deadline:
			h.t.Fatalf("no slack message mentioning %q; saw %q", contains, seen)
		}
	}
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// --- tests -------------------------------------------------------------------

func TestRungs(t *testing.T) {
	const small = 100 << 20
	tests := []struct {
		name string
		run  func(h *harness)
	}{
		{"notice after four ticks over the CPU threshold", func(h *harness) {
			h.ticks(3, 0.30, 0, 2, small)
			if a := h.echo(); a.DBState != domain.DBStateOK {
				t.Fatalf("state after 3 ticks: %s", a.DBState)
			}
			h.tick(0.30, 0, 2, small)
			a := h.echo()
			if a.DBState != domain.DBStateNotice || a.DBStateUntil == nil || !a.DBStateUntil.Equal(h.clock.Add(10*time.Minute)) {
				t.Fatalf("state after 4 ticks: %+v", a)
			}
			for _, want := range []string{"Heads up", "30%", "for the last 2 minutes", "`SELECT * FROM orders o, items i` (12 s)", "without an index"} {
				if !strings.Contains(a.DBStateReason, want) {
					t.Fatalf("reason %q lacks %q", a.DBStateReason, want)
				}
			}
			if ev, ok := h.st.lastAudit("db.notice"); !ok || ev.ActorEmail != "system" || ev.AppName != "echo" {
				t.Fatalf("audit: %+v %v", ev, ok)
			}
			if k := h.st.kinds(); len(k) != 1 || k[0] != "notice" {
				t.Fatalf("incidents: %v", k)
			}
			h.wantSlack("database heads-up")
			// Nothing changed on the instance, and the same load does not
			// notice again inside ten minutes.
			h.ticks(6, 0.30, 0, 2, small)
			if len(h.prov.calls) != 0 || len(h.st.kinds()) != 1 {
				t.Fatalf("notice touched the instance or repeated: %v %v", h.prov.calls, h.st.kinds())
			}
			// Once the notice expires with the load gone, the state is ok again.
			h.tickAfter(11*time.Minute, 0, 0, 1, small)
			if a := h.echo(); a.DBState != domain.DBStateOK || a.DBStateReason != "" {
				t.Fatalf("after expiry: %+v", a)
			}
		}},
		{"notice on disk reads", func(h *harness) {
			h.ticks(4, 0.05, 0.7, 2, small)
			a := h.echo()
			if a.DBState != domain.DBStateNotice || !strings.Contains(a.DBStateReason, "70% of the database server's disk reads") {
				t.Fatalf("io notice: %+v", a)
			}
		}},
		{"notice when every connection is in use", func(h *harness) {
			h.ticks(4, 0.01, 0, provision.DefaultLimits.Connections, small)
			a := h.echo()
			if a.DBState != domain.DBStateNotice || !strings.Contains(a.DBStateReason, "used all 10 connections its database comes with") {
				t.Fatalf("connections notice: %+v", a)
			}
		}},
		{"cooldown after ten ticks over the cooldown threshold", func(h *harness) {
			h.ticks(9, 0.45, 0, 4, small)
			if a := h.echo(); a.DBState != domain.DBStateNotice {
				t.Fatalf("expected the notice first, got %s", a.DBState)
			}
			h.tick(0.45, 0, 4, small)
			a := h.echo()
			if a.DBState != domain.DBStateCooldown || a.DBStateUntil == nil || !a.DBStateUntil.Equal(h.clock.Add(time.Hour)) {
				t.Fatalf("cooldown: %+v", a)
			}
			for _, want := range []string{"Cooling down until 15:05 UTC", "45% of the database server's CPU for 5 minutes", "one connection until then", "then push a fix"} {
				if !strings.Contains(a.DBStateReason, want) {
					t.Fatalf("reason %q lacks %q", a.DBStateReason, want)
				}
			}
			if !h.prov.has("limit:echo:1") || !h.prov.has("terminate:echo") {
				t.Fatalf("instance calls: %v", h.prov.calls)
			}
			if ev, ok := h.st.lastAudit("db.cooldown"); !ok || ev.Detail["until"] == nil {
				t.Fatalf("audit: %+v %v", ev, ok)
			}
			h.wantSlack("cooling down")
			// While cooling down the load is ignored: no second cooldown.
			h.ticks(12, 0.9, 0, 1, small)
			if n := h.prov.count("limit:echo:1"); n != 1 {
				t.Fatalf("cooldown repeated: %v", h.prov.calls)
			}
		}},
		{"the timer lifts a cooldown", func(h *harness) {
			h.ticks(10, 0.5, 0, 4, small)
			if a := h.echo(); a.DBState != domain.DBStateCooldown {
				t.Fatalf("setup: %s", a.DBState)
			}
			h.tickAfter(59*time.Minute, 0, 0, 1, small)
			if a := h.echo(); a.DBState != domain.DBStateCooldown {
				t.Fatalf("lifted early: %+v", a)
			}
			h.tickAfter(2*time.Minute, 0, 0, 1, small)
			a := h.echo()
			if a.DBState != domain.DBStateOK || a.DBStateUntil != nil || a.DBStateReason != "" {
				t.Fatalf("after timer: %+v", a)
			}
			if !h.prov.has("ensure:echo") {
				t.Fatalf("limits not restored: %v", h.prov.calls)
			}
			if ev, ok := h.st.lastAudit("db.lift"); !ok || ev.Detail["by"] != "timer" || ev.ActorEmail != "system" {
				t.Fatalf("lift audit: %+v %v", ev, ok)
			}
		}},
		{"the third notice in an hour is a cooldown", func(h *harness) {
			for i := 1; i <= 2; i++ {
				h.ticks(4, 0.30, 0, 2, small)
				if a := h.echo(); a.DBState != domain.DBStateNotice {
					t.Fatalf("notice %d: %s", i, a.DBState)
				}
				h.tickAfter(11*time.Minute, 0, 0, 1, small)
			}
			h.ticks(4, 0.30, 0, 2, small)
			a := h.echo()
			if a.DBState != domain.DBStateCooldown || !strings.Contains(a.DBStateReason, "third heads-up in an hour") {
				t.Fatalf("third notice: %+v", a)
			}
			if k := h.st.kinds(); strings.Join(k, ",") != "notice,notice,notice,cooldown" {
				t.Fatalf("incidents: %v", k)
			}
		}},
		{"the third cooldown in a day is a suspension", func(h *harness) {
			for i := 1; i <= 2; i++ {
				h.ticks(10, 0.5, 0, 4, small)
				if a := h.echo(); a.DBState != domain.DBStateCooldown {
					t.Fatalf("cooldown %d: %s", i, a.DBState)
				}
				h.tickAfter(61*time.Minute, 0, 0, 1, small)
				if a := h.echo(); a.DBState != domain.DBStateOK {
					t.Fatalf("lift %d: %s", i, a.DBState)
				}
			}
			h.ticks(10, 0.5, 0, 4, small)
			a := h.echo()
			// A suspension carries an expiry now: it lifts on its own after
			// a day, and the workspace can resume it sooner.
			if a.DBState != domain.DBStateSuspended || a.DBStateUntil == nil || !strings.Contains(a.DBStateReason, "cooled down three times in 24 hours") {
				t.Fatalf("suspend: %+v", a)
			}
			if !h.prov.has("limit:echo:0") {
				t.Fatalf("instance calls: %v", h.prov.calls)
			}
			if _, ok := h.st.lastAudit("db.suspend"); !ok {
				t.Fatal("no db.suspend audit")
			}
			if n := h.prov.count("limit:echo:1"); n != 2 {
				t.Fatalf("expected two cooldowns before the suspension, got %d", n)
			}
			// Suspended stays suspended: no timer, no further rungs.
			h.tickAfter(3*time.Hour, 0.9, 0, 4, small)
			h.ticks(12, 0.9, 0, 4, small)
			if a := h.echo(); a.DBState != domain.DBStateSuspended {
				t.Fatalf("suspension lifted itself: %s", a.DBState)
			}
			if n := h.st.countAudit("db.suspend"); n != 1 {
				t.Fatalf("suspend audited %d times", n)
			}
		}},
		{"read-only at the storage cap and writable below it", func(h *harness) {
			h.tick(0, 0, 1, 1700<<20)
			a := h.echo()
			if a.DBReadOnly || a.DBSizeBytes != 1700<<20 || a.DBMeasuredAt == nil {
				t.Fatalf("size warning tick: %+v", a)
			}
			if k := h.st.kinds(); strings.Join(k, ",") != "size_warning" {
				t.Fatalf("incidents: %v", k)
			}
			if ev, ok := h.st.lastAudit("db.size_warning"); !ok || !strings.Contains(ev.Detail["reason"].(string), "1.7 GB of the 2 GB") {
				t.Fatalf("size warning audit: %+v %v", ev, ok)
			}
			h.ticks(3, 0, 0, 1, 1800<<20)
			if k := h.st.kinds(); len(k) != 1 {
				t.Fatalf("size warning repeated inside a day: %v", k)
			}
			h.tick(0, 0, 1, 2*gb+5)
			a = h.echo()
			if !a.DBReadOnly || a.DBState != domain.DBStateOK {
				t.Fatalf("read-only: %+v", a)
			}
			if !h.prov.has("readonly:echo:on") || !h.prov.has("terminate:echo") {
				t.Fatalf("instance calls: %v", h.prov.calls)
			}
			if ev, ok := h.st.lastAudit("db.readonly"); !ok || !strings.Contains(ev.Detail["reason"].(string), "read-only") {
				t.Fatalf("readonly audit: %+v %v", ev, ok)
			}
			h.ticks(2, 0, 0, 1, 2*gb+5)
			if n := h.prov.count("readonly:echo:on"); n != 1 {
				t.Fatalf("read-only repeated: %v", h.prov.calls)
			}
			h.tick(0, 0, 1, 1*gb)
			a = h.echo()
			if a.DBReadOnly || !h.prov.has("readonly:echo:off") {
				t.Fatalf("writable again: %+v %v", a, h.prov.calls)
			}
			if _, ok := h.st.lastAudit("db.writable"); !ok {
				t.Fatal("no db.writable audit")
			}
		}},
		{"admin actions", func(h *harness) {
			admin := domain.User{ID: "u9", Email: "alex@example.com", Role: domain.RoleAdmin}
			ctx := context.Background()
			if err := h.g.Cooldown(ctx, admin, h.echo()); err != nil {
				t.Fatal(err)
			}
			a := h.echo()
			if a.DBState != domain.DBStateCooldown || !strings.Contains(a.DBStateReason, "the database has one connection until then") || !h.prov.has("limit:echo:1") {
				t.Fatalf("manual cooldown: %+v", a)
			}
			if ev, _ := h.st.lastAudit("db.cooldown"); ev.ActorEmail != admin.Email || ev.ActorID != admin.ID {
				t.Fatalf("manual cooldown actor: %+v", ev)
			}
			if err := h.g.Suspend(ctx, admin, h.echo()); err != nil {
				t.Fatal(err)
			}
			if a := h.echo(); a.DBState != domain.DBStateSuspended || !h.prov.has("limit:echo:0") {
				t.Fatalf("manual suspend: %+v", a)
			}
			if err := h.g.Lift(ctx, admin, h.echo()); err != nil {
				t.Fatal(err)
			}
			a = h.echo()
			if a.DBState != domain.DBStateOK || !h.prov.has("ensure:echo") {
				t.Fatalf("manual lift: %+v", a)
			}
			if ev, _ := h.st.lastAudit("db.lift"); ev.Detail["by"] != admin.Email || ev.Detail["from"] != "suspended" {
				t.Fatalf("lift audit: %+v", ev)
			}
			// A lift from the admin page stops the guard re-suspending on the
			// old incidents alone; the counters start over.
			h.tick(0, 0, 1, small)
			if a := h.echo(); a.DBState != domain.DBStateOK {
				t.Fatalf("after lift: %s", a.DBState)
			}
		}},
		{"snapshot for the admin page", func(h *harness) {
			h.ticks(2, 0.2, 0, 3, small)
			snap := h.g.Snapshot()
			if snap.MaxConnections != 100 || snap.Backends != 6 || !snap.SampledAt.Equal(h.clock) || len(snap.Apps) != 1 {
				t.Fatalf("snapshot: %+v", snap)
			}
			r := snap.Apps[0]
			if r.Name != "echo" || r.OwnerEmail != "sam@example.com" || r.Backends != 3 || r.Limit != 10 || r.ActiveShare < 0.19 || r.ActiveShare > 0.21 || r.SizeBytes != small || r.State != domain.DBStateOK {
				t.Fatalf("reading: %+v", r)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.run(newHarness(t)) })
	}
}

// A counter reset on the instance (a failover, pg_stat_reset) must not read
// as a huge negative share or a spurious notice.
func TestCounterResetIsIgnored(t *testing.T) {
	h := newHarness(t)
	h.ticks(3, 0.3, 0, 2, 100<<20)
	h.activeMS, h.appIO, h.totalIO = 0, 0, 0
	h.tick(0.3, 0, 2, 100<<20)
	if a := h.echo(); a.DBState != domain.DBStateOK {
		t.Fatalf("a reset produced %s", a.DBState)
	}
}

func TestReasonsNeverMentionOtherApps(t *testing.T) {
	r := reading{measured: true, activeShare: 0.5, ioShare: 0.9, backends: 10, longest: "select 1", longestFor: time.Second}
	texts := []string{
		noticeReason(2*time.Minute, r, false, 10), noticeReason(2*time.Minute, r, true, 10),
		noticeReason(2*time.Minute, reading{measured: true, ioShare: 0.7}, false, 10),
		cooldownReason(5*time.Minute, r, time.Now()), cooldownReason(5*time.Minute, reading{}, time.Now()),
		thirdNoticeReason(r, time.Now()), manualCooldownReason(time.Now()),
		suspendedReason(time.Now(), true), suspendedReason(time.Now(), false), ReadOnlyReason(3*gb, 2), SizeWarningReason(gb+700<<20, 2),
	}
	for _, s := range texts {
		// Nothing about another customer's app, and nothing that sends the
		// reader to the vendor: every rung is the workspace's to get out of.
		for _, banned := range []string{"fair use", "shared", "other app", "other customer", "noisy neighbor", "neighbour", "ask the", "ask them", "the airstrip team"} {
			if strings.Contains(strings.ToLower(s), banned) {
				t.Fatalf("%q contains %q", s, banned)
			}
		}
	}
}

func TestFormatting(t *testing.T) {
	if got := fmtBytes(2 * gb); got != "2 GB" {
		t.Fatalf("fmtBytes: %s", got)
	}
	if got := fmtBytes(1700 << 20); got != "1.7 GB" {
		t.Fatalf("fmtBytes: %s", got)
	}
	if got := fmtBytes(300 << 20); got != "300 MB" {
		t.Fatalf("fmtBytes: %s", got)
	}
	if got := fmtSpan(2 * time.Minute); got != "2 minutes" {
		t.Fatalf("fmtSpan: %s", got)
	}
	if got := fmtUntil(time.Date(2026, 9, 3, 15, 21, 0, 0, time.UTC)); got != "15:21 UTC" {
		t.Fatalf("fmtUntil: %s", got)
	}
}

// A suspension is not a wait for the vendor: it expires by itself, and a
// workspace admin can end it (or a cooldown) sooner, once a day per app.
func TestSuspensionExpiresByItself(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := domain.User{ID: "u9", Email: "alex@example.com", Role: domain.RoleAdmin}
	const small = 100 << 20

	if err := h.g.Suspend(ctx, admin, h.echo()); err != nil {
		t.Fatal(err)
	}
	a := h.echo()
	if a.DBState != domain.DBStateSuspended || a.DBStateUntil == nil {
		t.Fatalf("suspend: %+v", a)
	}
	if !strings.Contains(a.DBStateReason, "lifts on its own") || !strings.Contains(a.DBStateReason, "Resume") {
		t.Fatalf("the reason must name the way out: %q", a.DBStateReason)
	}
	// Still held the hour after.
	h.tickAfter(time.Hour, 0, 0, 1, small)
	if a := h.echo(); a.DBState != domain.DBStateSuspended {
		t.Fatalf("suspension ended early: %s", a.DBState)
	}
	// Gone a day later, with the standard limits back on the role.
	h.tickAfter(24*time.Hour, 0, 0, 1, small)
	if a := h.echo(); a.DBState != domain.DBStateOK {
		t.Fatalf("suspension did not expire: %+v", a)
	}
	if !h.prov.has("ensure:echo") {
		t.Fatalf("limits were not restored: %v", h.prov.calls)
	}
	if ev, ok := h.st.lastAudit("db.lift"); !ok || ev.Detail["by"] != "timer" {
		t.Fatalf("lift audit: %+v", ev)
	}
}

func TestResumeIsSelfServeOnceADay(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := domain.User{ID: "u9", Email: "alex@example.com", Role: domain.RoleAdmin}

	// Nothing to resume while the database is running normally.
	if err := h.g.Resume(ctx, admin, h.echo()); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("resume of a healthy database: %v", err)
	}

	if err := h.g.Suspend(ctx, admin, h.echo()); err != nil {
		t.Fatal(err)
	}
	if err := h.g.Resume(ctx, admin, h.echo()); err != nil {
		t.Fatalf("resume: %v", err)
	}
	a := h.echo()
	if a.DBState != domain.DBStateOK || a.DBStateUntil != nil || a.DBStateReason != "" {
		t.Fatalf("after the resume: %+v", a)
	}
	if !h.prov.has("ensure:echo") {
		t.Fatalf("limits were not restored: %v", h.prov.calls)
	}
	ev, ok := h.st.lastAudit("db.resume")
	if !ok || ev.ActorEmail != admin.Email || ev.ActorID != admin.ID || ev.Detail["from"] != "suspended" {
		t.Fatalf("resume audit: %+v", ev)
	}
	resumedAt := h.clock

	// A second one inside the window is refused, and says when the next is.
	if err := h.g.Cooldown(ctx, admin, h.echo()); err != nil {
		t.Fatal(err)
	}
	h.clock = h.clock.Add(time.Hour)
	err := h.g.Resume(ctx, admin, h.echo())
	var soon *TooSoonError
	if !errors.As(err, &soon) {
		t.Fatalf("second resume inside the window: %v", err)
	}
	if !soon.RetryAt.Equal(resumedAt.Add(ResumeEvery)) {
		t.Fatalf("retry at %s, want %s", soon.RetryAt, resumedAt.Add(ResumeEvery))
	}
	if a := h.echo(); a.DBState != domain.DBStateCooldown {
		t.Fatalf("a refused resume must change nothing: %+v", a)
	}

	// Once the window has passed it works again.
	h.clock = h.clock.Add(ResumeEvery)
	if err := h.g.Resume(ctx, admin, h.echo()); err != nil {
		t.Fatalf("resume after the window: %v", err)
	}
	if a := h.echo(); a.DBState != domain.DBStateOK {
		t.Fatalf("after the second resume: %+v", a)
	}
}

// The limits an app's database comes with are its tier's, not constants.
func TestLimitsFollowTheTier(t *testing.T) {
	h := newHarness(t)
	if l := h.g.LimitsFor(domain.TierStandard); l.Connections != 10 || l.StorageGB != 2 {
		t.Fatalf("standard: %+v", l)
	}
	if l := h.g.LimitsFor(domain.TierReliable); l.Connections != 20 || l.StorageGB != 10 {
		t.Fatalf("reliable: %+v", l)
	}
	if l := h.g.LimitsFor(""); l.Connections != 10 {
		t.Fatalf("an app with no tier reads as standard: %+v", l)
	}
	// The session defaults are the platform's and do not move with the tier.
	if l := h.g.LimitsFor(domain.TierReliable); l.StatementTimeout != provision.DefaultLimits.StatementTimeout {
		t.Fatalf("session defaults changed with the tier: %+v", l)
	}
}

// A database on the reliable tier turns read-only at its own, larger cap.
func TestStorageCapFollowsTheTier(t *testing.T) {
	h := newHarness(t)
	h.st.mu.Lock()
	h.st.apps["a1"].Tier = domain.TierReliable
	h.st.mu.Unlock()
	// Over the standard 2 GB cap, well under the reliable 10 GB one.
	h.tick(0, 0, 1, 3*gb)
	if a := h.echo(); a.DBReadOnly {
		t.Fatalf("3 GB is inside the reliable tier's 10 GB: %+v", a)
	}
	h.tick(0, 0, 1, 11*gb)
	if a := h.echo(); !a.DBReadOnly || !strings.Contains(a.DBStateReason+ReadOnlyReason(11*gb, 10), "10 GB") {
		t.Fatalf("11 GB is over it: %+v", a)
	}
}
