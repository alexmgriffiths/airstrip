package store

import (
	"airstrip/api/internal/domain"
	"context"
	"testing"
	"time"
)

func TestIntegrationBillingMinimumEditableOnlyBeforeCollection(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "draft-contract", false)
	if err := s.SetStripeCustomer(ctx, u.WorkspaceID, "cus_draft"); err != nil {
		t.Fatal(err)
	}
	for _, minimum := range []float64{5, 20, 20} {
		if err := s.ConfigureBillingContract(ctx, minimum); err != nil {
			t.Fatalf("draft minimum %v: %v", minimum, err)
		}
	}
	var budget int64
	if err := s.pool.QueryRow(ctx, `SELECT budget_micro_usd FROM billing_limit_history WHERE workspace_id=$1 ORDER BY effective_at DESC LIMIT 1`, u.WorkspaceID).Scan(&budget); err != nil || budget != 20000000 {
		t.Fatalf("draft authorization budget=%d: %v", budget, err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	if err := s.ConfigureCollectionStart(ctx, start); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureBillingContract(ctx, 20); err != nil {
		t.Fatalf("same contracted minimum: %v", err)
	}
	if err := s.ConfigureBillingContract(ctx, 25); err == nil {
		t.Fatal("changed an existing paid contract without migration")
	}
	if err := s.ConfigureCollectionStart(ctx, start.Add(time.Hour)); err == nil {
		t.Fatal("changed the collection boundary")
	}
	var minimum float64
	if err := s.pool.QueryRow(ctx, `SELECT minimum_usd FROM billing_contract_config`).Scan(&minimum); err != nil || minimum != 20 {
		t.Fatalf("rejected change mutated minimum: %v %v", minimum, err)
	}
}

func TestIntegrationAuthorizedUsageAndLateInvoice(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "contract", false)
	if err := s.ConfigureBillingContract(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStripeCustomer(ctx, u.WorkspaceID, "cus"); err != nil {
		t.Fatal(err)
	}
	b, err := s.GetWorkspaceBilling(ctx, u.WorkspaceID)
	if err != nil || b.AllowOverages {
		t.Fatalf("overages enabled by default: %+v %v", b, err)
	}
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"build_seconds": 1}); err != nil {
		t.Fatal(err)
	}
	from := time.Now().UTC().AddDate(0, -1, 0)
	from = time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	if _, err := s.pool.Exec(ctx, `UPDATE billing_price_history SET effective_at=$1`, from.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM billing_limit_history WHERE workspace_id=$1`, u.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		at     time.Time
		budget int
	}{{from, 5}, {from.Add(2 * time.Hour), 25}, {from.Add(4 * time.Hour), 5}} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO billing_limit_history VALUES($1,$2,$3)`, u.WorkspaceID, v.at, v.budget*1000000); err != nil {
			t.Fatal(err)
		}
	}
	observe := func(id string, at time.Time, q float64) {
		t.Helper()
		if err := s.ObserveUsage(ctx, domain.UsageEvent{ID: id, WorkspaceID: u.WorkspaceID, AppID: "deleted", Metric: "build_seconds", OccurredAt: at, Quantity: q}); err != nil {
			t.Fatal(err)
		}
	}
	observe("off", from.Add(time.Hour), 8)         // 5 authorized, 3 absorbed
	observe("on", from.Add(3*time.Hour), 10)       // 10 authorized; no retroactive charge for the prior 3
	observe("off-again", from.Add(5*time.Hour), 3) // all absorbed
	got, err := s.AuthorizedUsageTotal(ctx, u.WorkspaceID, from, to)
	if err != nil || got != 15 {
		t.Fatalf("authorized=%v %v", got, err)
	}
	invoice, err := s.FreezeInvoice(ctx, u.WorkspaceID, "cus", from, to, from, 5)
	if err != nil || invoice.AmountCents != 1500 {
		t.Fatalf("invoice=%+v %v", invoice, err)
	}
	observe("late-off", from.Add(6*time.Hour), 100)
	next, err := s.FreezeInvoice(ctx, u.WorkspaceID, "cus", to, to.AddDate(0, 1, 0), from, 5)
	if err != nil || next.AmountCents != 0 {
		t.Fatalf("late disabled overages billed: %+v %v", next, err)
	}
}
