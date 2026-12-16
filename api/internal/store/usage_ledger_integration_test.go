package store

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"airstrip/api/internal/domain"
)

func TestIntegrationUsageLedger(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "ledger", false)
	a := domain.App{ID: "meter-only", WorkspaceID: u.WorkspaceID, Runtime: domain.RuntimeContainer, Tier: domain.TierStandard, CPU: 256, Replicas: 2}
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"compute/standard/256": 1, "app_seconds": 0, "build_seconds": .5}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 31, 23, 59, 30, 0, time.UTC)
	if err := s.SetComputeUsage(ctx, a, 2, start); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.MeterResources(ctx, start.Add(45*time.Second)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := s.SetComputeUsage(ctx, a, 0, start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	jan, err := s.LedgerTotal(ctx, u.WorkspaceID, start.Add(-time.Hour), start.Add(30*time.Second))
	if err != nil || jan != 60 {
		t.Fatalf("January partial span %v %v", jan, err)
	}
	feb, err := s.LedgerTotal(ctx, u.WorkspaceID, start.Add(30*time.Second), start.Add(time.Hour))
	if err != nil || feb != 60 {
		t.Fatalf("February partial span %v %v", feb, err)
	}
	// Prices change after the interval closed; historical events remain unchanged.
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"compute/standard/256": 2, "app_seconds": 0, "build_seconds": 1}); err != nil {
		t.Fatal(err)
	}
	jan, _ = s.LedgerTotal(ctx, u.WorkspaceID, start.Add(-time.Hour), start.Add(30*time.Second))
	if jan != 60 {
		t.Fatalf("historical usage repriced: %v", jan)
	}
	obs := domain.UsageEvent{ID: "build/test", WorkspaceID: u.WorkspaceID, AppID: a.ID, Metric: "build_seconds", OccurredAt: time.Now(), Quantity: 12}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.ObserveUsage(ctx, obs); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	obs.Quantity = 15
	if err := s.ObserveUsage(ctx, obs); err != nil {
		t.Fatal(err)
	}
	total, _ := s.LedgerTotal(ctx, u.WorkspaceID, obs.OccurredAt.Add(-time.Second), obs.OccurredAt.Add(time.Second))
	if math.Abs(total-15) > .000001 {
		t.Fatalf("observation retries double-counted: %v", total)
	}
	obs.Quantity = 14
	if err := s.ObserveUsage(ctx, obs); err == nil {
		t.Fatal("provider correction must require reconciliation")
	}
	obs.Quantity = 15
	obs.WorkspaceID = "other"
	if err := s.ObserveUsage(ctx, obs); err == nil {
		t.Fatal("observation identity must include ownership")
	}
}
func TestIntegrationInvoiceFreezeAndLateUsage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "invoice", false)
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"build_seconds": 1, "app_seconds": 0}); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	// Give the fixture an explicitly historical price.
	if _, err := s.pool.Exec(ctx, `UPDATE billing_price_history SET effective_at=$1`, from); err != nil {
		t.Fatal(err)
	}
	event := domain.UsageEvent{ID: "first", WorkspaceID: u.WorkspaceID, AppID: "deleted-app", Metric: "build_seconds", OccurredAt: from.Add(time.Hour), Quantity: 2.345}
	if err := s.RecordUsage(ctx, event); err != nil {
		t.Fatal(err)
	}
	activity := event
	activity.ID = "activity"
	activity.Metric = "app_seconds"
	activity.Quantity = 60
	if err := s.RecordUsage(ctx, activity); err != nil {
		t.Fatal(err)
	}
	first, err := s.FreezeInvoice(ctx, u.WorkspaceID, "cus", from, to, from, 5)
	if err != nil {
		t.Fatal(err)
	}
	if first.AmountCents != 500 {
		t.Fatalf("minimum: %+v", first)
	}
	event.ID = "late"
	event.Quantity = 7.005
	if err := s.RecordUsage(ctx, event); err != nil {
		t.Fatal(err)
	}
	retry, err := s.FreezeInvoice(ctx, u.WorkspaceID, "cus", from, to, from, 500)
	if err != nil || retry.ID != first.ID || retry.AmountCents != 500 {
		t.Fatalf("frozen retry changed: %+v %v", retry, err)
	}
	next, err := s.FreezeInvoice(ctx, u.WorkspaceID, "cus", to, to.AddDate(0, 1, 0), from, 5)
	if err != nil {
		t.Fatal(err)
	}
	if next.AmountCents != 435 {
		t.Fatalf("late adjustment/round once: %+v", next)
	}
	next.StripeID = "in_1"
	next.Status = "payment_failed"
	if err := s.SaveInvoice(ctx, next); err != nil {
		t.Fatal(err)
	}
	if debt, err := s.HasPaymentDebt(ctx, u.WorkspaceID); err != nil || !debt {
		t.Fatalf("debt: %v %v", debt, err)
	}
	next.Status = "paid"
	if err := s.ApplyInvoiceWebhook(ctx, "evt_1", next); err != nil {
		t.Fatal(err)
	}
	next.Status = "payment_failed"
	if err := s.ApplyInvoiceWebhook(ctx, "evt_1", next); err != nil {
		t.Fatal(err)
	}
	saved, _ := s.GetInvoice(ctx, next.ID)
	if saved.Status != "paid" {
		t.Fatal("duplicate webhook changed status")
	}
}

func TestIntegrationExemptionHistoryAndCollectionBoundary(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "exempt-ledger", false)
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.ConfigureUsagePrices(ctx, map[string]float64{"build_seconds": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE billing_price_history SET effective_at=$1`, from); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBillingExempt(ctx, u.WorkspaceID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE billing_exemption_history SET effective_at=$1 WHERE workspace_id=$2 AND exempt`, from, u.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBillingExempt(ctx, u.WorkspaceID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE billing_exemption_history SET effective_at=$1 WHERE workspace_id=$2 AND NOT exempt`, from.AddDate(0, 1, 0), u.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	e := domain.UsageEvent{ID: "free-build", WorkspaceID: u.WorkspaceID, AppID: "app", Metric: "build_seconds", OccurredAt: from.Add(time.Hour), Quantity: 10}
	if err := s.RecordUsage(ctx, e); err != nil {
		t.Fatal(err)
	}
	e.ID = "paid-build"
	e.OccurredAt = from.AddDate(0, 1, 0).Add(time.Hour)
	if err := s.RecordUsage(ctx, e); err != nil {
		t.Fatal(err)
	}
	total, err := s.LedgerTotal(ctx, u.WorkspaceID, from, from.AddDate(0, 2, 0))
	if err != nil || total != 10 {
		t.Fatalf("free usage charged after exemption ended: %v %v", total, err)
	}
	free, err := s.FreezeInvoice(ctx, u.WorkspaceID, "cus", from, from.AddDate(0, 1, 0), from, 5)
	if err != nil || free.AmountCents != 0 {
		t.Fatalf("free month received a minimum: %+v %v", free, err)
	}
	if err := s.ConfigureCollectionStart(ctx, from); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureCollectionStart(ctx, from); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureCollectionStart(ctx, from.Add(-time.Hour)); err == nil {
		t.Fatal("collection boundary changed silently")
	}
}
