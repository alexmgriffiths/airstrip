package store

import (
	"context"
	"testing"
	"time"

	"airstrip/api/internal/domain"
)

func TestIntegrationBilling(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "billy", false)
	other := signIn(t, s, "olga", false)

	// No row yet: the defaults.
	b, err := s.GetWorkspaceBilling(ctx, u.WorkspaceID)
	if err != nil || b.WorkspaceID != u.WorkspaceID || b.CapUSD != domain.DefaultCapUSD || b.Exempt || b.PaymentMethod != nil || b.StripeCustomerID != "" {
		t.Fatalf("defaults: %+v %v", b, err)
	}
	// Each setter creates the row on first use and keeps the rest.
	if err := s.SetBillingCap(ctx, u.WorkspaceID, 60); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStripeCustomer(ctx, u.WorkspaceID, "cus_1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPaymentMethod(ctx, u.WorkspaceID, domain.PaymentMethod{ID: "pm_1", Brand: "visa", Last4: "4242", ExpMonth: 12, ExpYear: 2030}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBillingExempt(ctx, u.WorkspaceID, true); err != nil {
		t.Fatal(err)
	}
	b, _ = s.GetWorkspaceBilling(ctx, u.WorkspaceID)
	if b.CapUSD != 60 || b.StripeCustomerID != "cus_1" || !b.Exempt || b.PaymentMethod == nil || b.PaymentMethod.Brand != "visa" || b.PaymentMethod.Last4 != "4242" || b.PaymentMethod.ExpMonth != 12 || b.PaymentMethod.ExpYear != 2030 || b.UpdatedAt.IsZero() {
		t.Fatalf("after setters: %+v", b)
	}
	// Another workspace is untouched.
	if ob, _ := s.GetWorkspaceBilling(ctx, other.WorkspaceID); ob.CapUSD != domain.DefaultCapUSD || ob.PaymentMethod != nil {
		t.Fatalf("other workspace: %+v", ob)
	}

	// Usage: the upsert adds up per app, day and tier; the cpu column
	// follows the latest write.
	day := time.Date(2026, 9, 4, 23, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := s.AddUsageHours(ctx, u.WorkspaceID, "app-a", day, domain.TierStandard, 256, 2); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddUsageHours(ctx, u.WorkspaceID, "app-a", day.Add(time.Hour), domain.TierStandard, 256, 1); err != nil { // next UTC day
		t.Fatal(err)
	}
	if err := s.AddUsageHours(ctx, u.WorkspaceID, "app-a", day, domain.TierReliable, 512, 0.5); err != nil { // tier change mid-day
		t.Fatal(err)
	}
	if err := s.AddUsageHours(ctx, u.WorkspaceID, "app-b", day, domain.TierStandard, 1024, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.AddUsageHours(ctx, other.WorkspaceID, "app-z", day, domain.TierStandard, 256, 100); err != nil {
		t.Fatal(err)
	}
	if err := s.AddUsageHours(ctx, u.WorkspaceID, "app-a", day, domain.AppTier("gold"), 256, 1); err == nil {
		t.Fatal("the tier check must reject unknown tiers")
	}
	from, to := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	rows, err := s.SumUsage(ctx, u.WorkspaceID, from, to)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"reliable/512": 0.5, "standard/1024": 1, "standard/256": 7}
	if len(rows) != len(want) {
		t.Fatalf("sum rows: %+v", rows)
	}
	for _, r := range rows {
		k := string(r.Tier) + "/" + itoa(r.CPU)
		if want[k] != r.Hours {
			t.Fatalf("%s: %v want %v (%+v)", k, r.Hours, want[k], rows)
		}
	}
	// The range is half-open on UTC dates: the 5th's hour is outside [1st, 5th).
	rows, _ = s.SumUsage(ctx, u.WorkspaceID, from, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC))
	var std float64
	for _, r := range rows {
		if r.Tier == domain.TierStandard && r.CPU == 256 {
			std = r.Hours
		}
	}
	if std != 6 {
		t.Fatalf("standard-256 through the 4th: %v", std)
	}
	if rows, _ := s.SumUsage(ctx, u.WorkspaceID, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), from); len(rows) != 0 {
		t.Fatalf("last month: %+v", rows)
	}

	// apps.tier: standard by default, stored and updated when set, rejected when bad.
	app := domain.App{WorkspaceID: u.WorkspaceID, OwnerID: u.ID, RepoID: 11, RepoFullName: "acme/tiered", InstallationID: 7, DefaultBranch: "main",
		Name: "tiered", Builder: domain.BuilderBuildpacks, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1, Status: domain.AppStatusNew, Kind: domain.AppKindWeb}
	if err := s.CreateApp(ctx, &app); err != nil {
		t.Fatal(err)
	}
	if app.Tier != domain.TierStandard {
		t.Fatalf("default tier: %q", app.Tier)
	}
	app.Tier = domain.TierReliable
	if err := s.UpdateAppSettings(ctx, app); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetAppByID(ctx, app.ID); got.Tier != domain.TierReliable {
		t.Fatalf("updated tier: %q", got.Tier)
	}
	reliable := app
	reliable.ID, reliable.Name, reliable.RepoID, reliable.Slug, reliable.Tier = "", "reliable-from-start", 12, "", domain.TierReliable
	if err := s.CreateApp(ctx, &reliable); err != nil || reliable.Tier != domain.TierReliable {
		t.Fatalf("create reliable: %v %q", err, reliable.Tier)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE apps SET tier = 'gold' WHERE id = $1`, app.ID); err == nil {
		t.Fatal("the tier check must reject unknown tiers")
	}

	// Deleting the workspace cascades the billing row and the usage.
	if _, err := s.pool.Exec(ctx, `DELETE FROM apps WHERE workspace_id = $1`, other.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM workspaces WHERE id = $1`, other.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if rows, _ := s.SumUsage(ctx, other.WorkspaceID, from, to); len(rows) != 0 {
		t.Fatalf("usage after workspace delete: %+v", rows)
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
