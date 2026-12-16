package billing

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
)

// fakeStore is the billing store in memory.
type fakeStore struct {
	workspaces map[string]domain.Workspace
	billing    map[string]domain.WorkspaceBilling
	usage      []usageRow
	apps       []domain.App
	sumErr     error
	intervals  map[string]bool
}

type usageRow struct {
	ws, app string
	day     time.Time
	tier    domain.AppTier
	cpu     int
	hours   float64
}

func newFakeStore() *fakeStore {
	return &fakeStore{workspaces: map[string]domain.Workspace{}, billing: map[string]domain.WorkspaceBilling{}}
}

func (f *fakeStore) GetWorkspace(_ context.Context, id string) (domain.Workspace, error) {
	w, ok := f.workspaces[id]
	if !ok {
		return domain.Workspace{}, errors.New("not found")
	}
	return w, nil
}
func (f *fakeStore) GetWorkspaceBilling(_ context.Context, id string) (domain.WorkspaceBilling, error) {
	b, ok := f.billing[id]
	if !ok {
		return domain.WorkspaceBilling{WorkspaceID: id, CapUSD: domain.DefaultCapUSD}, nil
	}
	return b, nil
}
func (f *fakeStore) get(id string) domain.WorkspaceBilling {
	b, _ := f.GetWorkspaceBilling(context.Background(), id)
	return b
}
func (f *fakeStore) SetStripeCustomer(_ context.Context, id, cust string) error {
	b := f.get(id)
	b.StripeCustomerID = cust
	f.billing[id] = b
	return nil
}
func (f *fakeStore) SetPaymentMethod(_ context.Context, id string, pm domain.PaymentMethod) error {
	b := f.get(id)
	b.PaymentMethod = &pm
	f.billing[id] = b
	return nil
}
func (f *fakeStore) SetBillingCap(_ context.Context, id string, cap int) error {
	b := f.get(id)
	b.CapUSD = cap
	f.billing[id] = b
	return nil
}
func (f *fakeStore) SetBillingExempt(_ context.Context, id string, exempt bool) error {
	b := f.get(id)
	b.Exempt = exempt
	f.billing[id] = b
	return nil
}
func (f *fakeStore) SumUsage(_ context.Context, ws string, from, to time.Time) ([]domain.UsageSummary, error) {
	if f.sumErr != nil {
		return nil, f.sumErr
	}
	acc := map[[2]any]float64{}
	var order [][2]any
	for _, u := range f.usage {
		if u.ws != ws || u.day.Before(from) || !u.day.Before(to) {
			continue
		}
		k := [2]any{u.tier, u.cpu}
		if _, ok := acc[k]; !ok {
			order = append(order, k)
		}
		acc[k] += u.hours
	}
	out := []domain.UsageSummary{}
	for _, k := range order {
		out = append(out, domain.UsageSummary{Tier: k[0].(domain.AppTier), CPU: k[1].(int), Hours: acc[k]})
	}
	return out, nil
}
func (f *fakeStore) AddUsageHours(_ context.Context, ws, app string, day time.Time, tier domain.AppTier, cpu int, hours float64) error {
	d := time.Date(day.UTC().Year(), day.UTC().Month(), day.UTC().Day(), 0, 0, 0, 0, time.UTC)
	for i := range f.usage {
		u := &f.usage[i]
		if u.ws == ws && u.app == app && u.day.Equal(d) && u.tier == tier && u.cpu == cpu {
			u.hours += hours
			u.cpu = cpu
			return nil
		}
	}
	f.usage = append(f.usage, usageRow{ws: ws, app: app, day: d, tier: tier, cpu: cpu, hours: hours})
	return nil
}
func (f *fakeStore) ListApps(context.Context, string) ([]domain.App, error) {
	return append([]domain.App(nil), f.apps...), nil
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// --- rates -------------------------------------------------------------------

func TestRatesAndCost(t *testing.T) {
	r := DefaultRates()
	cases := []struct {
		tier  domain.AppTier
		cpu   int
		hours float64
		want  float64
	}{
		{domain.TierStandard, 256, 730, 7},
		{domain.TierStandard, 512, 730, 15},
		{domain.TierStandard, 1024, 730, 30},
		{domain.TierReliable, 256, 730, 25},
		{domain.TierReliable, 512, 365, 25},
		{domain.TierReliable, 1024, 73, 10},
		{domain.TierStandard, 256, 1, 7.0 / 730},
		{domain.TierStandard, 2048, 730, 60}, // larger allocations scale rather than silently using the 1-vCPU rate
		{domain.AppTier("weird"), 256, 730, 7},
	}
	for _, c := range cases {
		if got := r.Cost(c.hours, c.tier, c.cpu); !near(got, c.want) {
			t.Errorf("Cost(%v, %s, %d) = %v, want %v", c.hours, c.tier, c.cpu, got, c.want)
		}
	}
	cfg := config.Config{PriceStandard: config.TierPrices{CPU256: 1, CPU512: 2, CPU1024: 3}, PriceReliable: config.TierPrices{CPU256: 4, CPU512: 5, CPU1024: 6}}
	fr := RatesFromConfig(cfg)
	if fr.Monthly(domain.TierStandard, 512) != 2 || fr.Monthly(domain.TierReliable, 1024) != 6 {
		t.Fatalf("RatesFromConfig: %v", fr)
	}
}

func TestMonthToDate(t *testing.T) {
	st := newFakeStore()
	now := time.Date(2026, time.September, 15, 10, 30, 0, 0, time.UTC)
	// This month: 100 standard-256 hours and 10 reliable-1024 hours.
	st.usage = []usageRow{
		{ws: "ws1", app: "a", day: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), tier: domain.TierStandard, cpu: 256, hours: 60},
		{ws: "ws1", app: "a", day: time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC), tier: domain.TierStandard, cpu: 256, hours: 40},
		{ws: "ws1", app: "b", day: time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC), tier: domain.TierReliable, cpu: 1024, hours: 10},
		// Last month and next month do not count; neither does another workspace.
		{ws: "ws1", app: "a", day: time.Date(2026, 8, 31, 0, 0, 0, 0, time.UTC), tier: domain.TierStandard, cpu: 256, hours: 700},
		{ws: "ws1", app: "a", day: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), tier: domain.TierStandard, cpu: 256, hours: 700},
		{ws: "ws2", app: "z", day: time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC), tier: domain.TierReliable, cpu: 1024, hours: 700},
	}
	want := 100*7.0/730 + 10*100.0/730
	got, err := MonthToDate(context.Background(), st, DefaultRates(), 0, "ws1", now)
	if err != nil || !near(got, want) {
		t.Fatalf("MonthToDate = %v (%v), want %v", got, err, want)
	}
	// The minimum floors the month.
	got, _ = MonthToDate(context.Background(), st, DefaultRates(), 5, "ws1", now)
	if !near(got, 5) {
		t.Fatalf("with minimum: %v", got)
	}
	// Above the minimum it is the real sum.
	st.usage = append(st.usage, usageRow{ws: "ws1", app: "b", day: time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC), tier: domain.TierReliable, cpu: 1024, hours: 730})
	got, _ = MonthToDate(context.Background(), st, DefaultRates(), 5, "ws1", now)
	if !near(got, want+100) {
		t.Fatalf("above minimum: %v, want %v", got, want+100)
	}
	// Nothing at all is still the minimum.
	got, _ = MonthToDate(context.Background(), st, DefaultRates(), 5, "nobody", now)
	if !near(got, 5) {
		t.Fatalf("empty month: %v", got)
	}
	from, to := MonthBounds(time.Date(2026, 12, 31, 23, 59, 0, 0, time.FixedZone("x", 5*3600)))
	if !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("MonthBounds: %v %v", from, to)
	}
}

// --- meter -------------------------------------------------------------------

func TestMeterTick(t *testing.T) {
	st := newFakeStore()
	st.apps = []domain.App{
		{ID: "a", Name: "web", WorkspaceID: "ws1", Status: domain.AppStatusActive, Kind: domain.AppKindWeb, Replicas: 2, CPU: 512, Tier: domain.TierReliable},
		{ID: "b", Name: "legacy", WorkspaceID: "ws1", Status: domain.AppStatusActive, Replicas: 1, CPU: 256}, // no kind, no tier: web, standard
		{ID: "c", Name: "off", WorkspaceID: "ws1", Status: domain.AppStatusActive, Kind: domain.AppKindWeb, Replicas: 0, CPU: 256},
		{ID: "d", Name: "new", WorkspaceID: "ws1", Status: domain.AppStatusNew, Kind: domain.AppKindWeb, Replicas: 1, CPU: 256},
		{ID: "e", Name: "job", WorkspaceID: "ws2", Status: domain.AppStatusActive, Kind: domain.AppKindJob, Replicas: 0, CPU: 256},
		{ID: "f", Name: "gone", WorkspaceID: "ws2", Status: domain.AppStatusDeleting, Kind: domain.AppKindWeb, Replicas: 1, CPU: 256},
	}
	clock := time.Date(2026, 9, 5, 0, 30, 0, 0, time.UTC)
	m := &Meter{Store: st, Now: func() time.Time { return clock }}
	if err := m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(st.usage) != 2 {
		t.Fatalf("usage rows: %+v", st.usage)
	}
	if u := st.usage[0]; u.app != "a" || u.tier != domain.TierReliable || u.cpu != 512 || u.hours != 2 || !u.day.Equal(time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("app a: %+v", u)
	}
	if u := st.usage[1]; u.app != "b" || u.tier != domain.TierStandard || u.hours != 1 {
		t.Fatalf("app b: %+v", u)
	}
	// The next hour is a new UTC day: a new row, and the old one is untouched.
	clock = clock.Add(time.Hour)
	_ = m.Tick(context.Background())
	if len(st.usage) != 4 || st.usage[0].hours != 2 || !st.usage[2].day.Equal(time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("after midnight: %+v", st.usage)
	}
	// The same day again adds up.
	clock = clock.Add(time.Hour)
	_ = m.Tick(context.Background())
	if len(st.usage) != 4 || st.usage[2].hours != 4 || st.usage[3].hours != 2 {
		t.Fatalf("same day: %+v", st.usage)
	}
	// What the month now costs: 2 reliable-512 hours on the 4th plus 4 on the 5th, 1 + 2 standard-256.
	got, _ := MonthToDate(context.Background(), st, DefaultRates(), 0, "ws1", clock)
	if want := 6*50.0/730 + 3*7.0/730; !near(got, want) {
		t.Fatalf("month: %v want %v", got, want)
	}
}

// --- gate --------------------------------------------------------------------

func TestGateDecisions(t *testing.T) {
	card := &domain.PaymentMethod{ID: "pm_1", Brand: "visa", Last4: "4242", ExpMonth: 1, ExpYear: 2030}
	cases := []struct {
		name       string
		configured bool
		billing    *domain.WorkspaceBilling
		hours      float64 // reliable-1024 hours this month ($100/730 each)
		blocked    bool
		reason     string
	}{
		{name: "not configured", configured: false, billing: nil, hours: 730, blocked: false},
		{name: "no row", configured: true, billing: nil, blocked: true, reason: ReasonNoCard},
		{name: "customer without card", configured: true, billing: &domain.WorkspaceBilling{StripeCustomerID: "cus_1", CapUSD: 25}, blocked: true, reason: ReasonNoCard},
		{name: "card, under cap", configured: true, billing: &domain.WorkspaceBilling{StripeCustomerID: "cus_1", PaymentMethod: card, CapUSD: 25}, hours: 100, blocked: false},
		{name: "card, at cap", configured: true, billing: &domain.WorkspaceBilling{StripeCustomerID: "cus_1", PaymentMethod: card, CapUSD: 25}, hours: 182.5, blocked: true, reason: ReasonCapped},
		{name: "card, over cap", configured: true, billing: &domain.WorkspaceBilling{StripeCustomerID: "cus_1", PaymentMethod: card, CapUSD: 25}, hours: 730, blocked: true, reason: ReasonCapped},
		{name: "minimum does not consume credit", configured: true, billing: &domain.WorkspaceBilling{StripeCustomerID: "cus_1", PaymentMethod: card, CapUSD: 5}, hours: 0, blocked: false},
		{name: "exempt without card", configured: true, billing: &domain.WorkspaceBilling{Exempt: true, CapUSD: 25}, hours: 730, blocked: false},
		{name: "exempt over cap", configured: true, billing: &domain.WorkspaceBilling{StripeCustomerID: "cus_1", PaymentMethod: card, Exempt: true, CapUSD: 25}, hours: 730, blocked: false},
	}
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newFakeStore()
			if c.billing != nil {
				b := *c.billing
				b.AllowOverages = true // these cases exercise the owner-selected cap
				b.WorkspaceID = "ws1"
				st.billing["ws1"] = b
			}
			if c.hours > 0 {
				st.usage = []usageRow{{ws: "ws1", app: "a", day: time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC), tier: domain.TierReliable, cpu: 1024, hours: c.hours}}
			}
			svc := &Service{Store: st, Rates: DefaultRates(), MinimumUSD: 5, ProductName: "Airstrip", Now: func() time.Time { return now }}
			if c.configured {
				svc.Stripe = &Stripe{Base: "http://127.0.0.1:1", Key: "sk"}
			}
			d, err := NewGate(svc).Check(context.Background(), "ws1")
			if err != nil {
				t.Fatal(err)
			}
			if d.Blocked != c.blocked || d.Reason != c.reason {
				t.Fatalf("decision: %+v", d)
			}
			if d.Blocked && d.Message == "" {
				t.Fatal("a blocked decision carries a message")
			}
			if c.reason == ReasonCapped && d.Message != "This workspace reached its monthly spending cap of $"+itoa(c.billing.CapUSD)+". Raise the cap in Workspace › Billing to deploy again." {
				t.Fatalf("capped message: %q", d.Message)
			}
			blocked, reason, msg := NewGate(svc).Hook()(context.Background(), "ws1")
			if blocked != d.Blocked || reason != d.Reason || msg != d.Message {
				t.Fatalf("hook disagrees: %v %q %q", blocked, reason, msg)
			}
			// Status reports the same, with exempt named.
			stt, err := svc.Status(context.Background(), "ws1")
			if err != nil {
				t.Fatal(err)
			}
			want := "ok"
			switch {
			case !c.configured:
				want = "ok"
			case c.billing != nil && c.billing.Exempt:
				want = "exempt"
			case d.Blocked:
				want = d.Reason
			}
			if stt.Status != want || stt.Configured != c.configured || stt.MinimumUSD != 5 {
				t.Fatalf("status: %+v want %s", stt, want)
			}
		})
	}
}

func TestGateFailsClosedOnStoreError(t *testing.T) {
	st := newFakeStore()
	st.billing["ws1"] = domain.WorkspaceBilling{StripeCustomerID: "cus_1", PaymentMethod: &domain.PaymentMethod{ID: "pm"}, CapUSD: 25}
	st.sumErr = errors.New("db down")
	svc := &Service{Store: st, Rates: DefaultRates(), MinimumUSD: 5, Stripe: &Stripe{Key: "sk"}}
	if _, err := NewGate(svc).Check(context.Background(), "ws1"); err == nil {
		t.Fatal("Check must surface the error")
	}
	if blocked, _, _ := NewGate(svc).Hook()(context.Background(), "ws1"); !blocked {
		t.Fatal("the hook must fail closed")
	}
	var nilGate *Gate
	if blocked, _, _ := nilGate.Hook()(context.Background(), "ws1"); blocked {
		t.Fatal("a nil gate never blocks")
	}
}

func TestServiceCapAndSetupFlow(t *testing.T) {
	st := newFakeStore()
	st.workspaces["ws1"] = domain.Workspace{ID: "ws1", Name: "Acme"}
	svc := &Service{Store: st, Rates: DefaultRates(), MinimumUSD: 5, ProductName: "Airstrip"}
	if err := svc.SetCap(context.Background(), "ws1", 4); !errors.Is(err, ErrBadCap) {
		t.Fatalf("cap 4: %v", err)
	}
	if err := svc.SetCap(context.Background(), "ws1", 10001); !errors.Is(err, ErrBadCap) {
		t.Fatalf("cap 10001: %v", err)
	}
	if err := svc.SetCap(context.Background(), "ws1", 40); err != nil || st.get("ws1").CapUSD != 40 {
		t.Fatalf("cap 40: %v %+v", err, st.get("ws1"))
	}
	// Not configured: setup and cards are refused, the cap still works.
	if _, err := svc.SetupIntent(context.Background(), "ws1"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("setup intent: %v", err)
	}
	if _, err := svc.AttachCard(context.Background(), "ws1", "pm_1"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("attach: %v", err)
	}

	// Configured: the customer is created once, then the intent.
	calls := 0
	var seen []stripeCall
	stripe, got := fakeStripeMulti(t, func(c stripeCall) (int, string) {
		calls++
		seen = append(seen, c)
		switch c.Path {
		case "/v1/customers":
			return 200, `{"id":"cus_9"}`
		case "/v1/setup_intents":
			return 200, `{"client_secret":"seti_secret"}`
		case "/v1/payment_methods/pm_1/attach", "/v1/customers/cus_9":
			return 200, `{}`
		case "/v1/payment_methods/pm_1":
			return 200, `{"id":"pm_1","customer":"cus_9","card":{"brand":"mastercard","last4":"5100","exp_month":3,"exp_year":2031}}`
		}
		return 404, `{"error":{"message":"no such route"}}`
	})
	_ = got
	svc.Stripe = stripe
	secret, err := svc.SetupIntent(context.Background(), "ws1")
	if err != nil || secret != "seti_secret" {
		t.Fatalf("setup intent: %q %v", secret, err)
	}
	if seen[0].Form.Get("name") != "Acme" || seen[0].Form.Get("metadata[workspace_id]") != "ws1" || seen[0].Idem != "ws-ws1-customer" {
		t.Fatalf("customer call: %+v", seen[0])
	}
	if seen[1].Form.Get("customer") != "cus_9" || seen[1].Idem == "" || seen[1].Idem == seen[0].Idem {
		t.Fatalf("setup intent call: %+v", seen[1])
	}
	if st.get("ws1").StripeCustomerID != "cus_9" {
		t.Fatal("customer id not stored")
	}
	// A second intent reuses the customer.
	if _, err := svc.SetupIntent(context.Background(), "ws1"); err != nil || calls != 3 {
		t.Fatalf("second intent: %v calls=%d", err, calls)
	}
	pm, err := svc.AttachCard(context.Background(), "ws1", "pm_1")
	if err != nil {
		t.Fatal(err)
	}
	if pm.Brand != "mastercard" || pm.Last4 != "5100" || pm.ExpMonth != 3 || pm.ExpYear != 2031 || pm.ID != "pm_1" {
		t.Fatalf("attached: %+v", pm)
	}
	if b := st.get("ws1"); b.PaymentMethod == nil || b.PaymentMethod.Last4 != "5100" {
		t.Fatalf("stored: %+v", b)
	}
	stt, _ := svc.Status(context.Background(), "ws1")
	if stt.Status != "ok" || stt.PaymentMethod == nil || stt.CapUSD != 40 {
		t.Fatalf("status after card: %+v", stt)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func (f *fakeStore) RecordUsageInterval(ctx context.Context, ws, app string, interval time.Time, tier domain.AppTier, cpu int, hours float64) error {
	if f.intervals == nil {
		f.intervals = map[string]bool{}
	}
	key := ws + "/" + app + "/" + interval.Format(time.RFC3339)
	if f.intervals[key] {
		return nil
	}
	f.intervals[key] = true
	return f.AddUsageHours(ctx, ws, app, interval, tier, cpu, hours)
}
