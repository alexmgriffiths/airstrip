package billing

import (
	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestPaidContractCannotEnableUnattributedProviderCharges(t *testing.T) {
	for metric := range IncludedAllowances {
		cfg := config.Config{BillingCollectionEnabled: true, BillingUsageRates: fmt.Sprintf(`{"%s":0.001}`, metric)}
		if _, err := ConfiguredUnitPrices(cfg); err == nil {
			t.Fatalf("enabled an uncontracted provider charge: %s", metric)
		}
		cfg.BillingCollectionEnabled = false
		if _, err := ConfiguredUnitPrices(cfg); err != nil {
			t.Fatalf("estimate-only pricing should remain available: %s: %v", metric, err)
		}
	}
}

type allowanceFake struct {
	*fakeStore
	lines []domain.UsageLine
	fresh []domain.UsageFreshness
	err   error
}

func (f *allowanceFake) SetBillingOverages(_ context.Context, ws string, enabled bool) error {
	b := f.get(ws)
	b.AllowOverages = enabled
	f.billing[ws] = b
	return nil
}

func TestOverageOptInRejectsLegacyCapBelowMinimum(t *testing.T) {
	ctx := context.Background()
	st := &allowanceFake{fakeStore: newFakeStore()}
	st.billing["ws"] = domain.WorkspaceBilling{CapUSD: 5}
	s := &Service{Store: st, MinimumUSD: 20}
	if err := s.SetOverages(ctx, "ws", true); !errors.Is(err, ErrBadCap) {
		t.Fatalf("legacy cap opt-in: %v", err)
	}
	if st.get("ws").AllowOverages {
		t.Fatal("rejected opt-in changed authorization")
	}
	if err := s.SetCap(ctx, "ws", 25); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOverages(ctx, "ws", true); err != nil || !st.get("ws").AllowOverages {
		t.Fatalf("corrected cap opt-in: %v", err)
	}
	if err := s.SetOverages(ctx, "ws", false); err != nil || st.get("ws").AllowOverages {
		t.Fatalf("disable overages: %v", err)
	}
}

func (f *allowanceFake) UsageLines(context.Context, string, time.Time, time.Time) ([]domain.UsageLine, error) {
	return f.lines, f.err
}
func (f *allowanceFake) UsageFreshness(context.Context, string) ([]domain.UsageFreshness, error) {
	return f.fresh, f.err
}
func TestAllowanceAndReportingFailuresRemainBlocked(t *testing.T) {
	st := &allowanceFake{fakeStore: newFakeStore(), lines: []domain.UsageLine{{Metric: "function_gb_seconds", Quantity: 20000}}}
	s := &Service{Store: st, CollectionEnabled: true}
	d, err := s.allowanceDecision(context.Background(), "ws")
	if err != nil || d.Reason != "allowance" {
		t.Fatalf("allowance: %+v %v", d, err)
	}
	st.lines = nil
	st.fresh = []domain.UsageFreshness{{Status: "stale"}}
	d, err = s.allowanceDecision(context.Background(), "ws")
	if err != nil || d.Reason != "usage_stale" {
		t.Fatalf("freshness: %+v %v", d, err)
	}
	st.err = errors.New("store unavailable")
	if _, err := s.allowanceDecision(context.Background(), "ws"); err == nil {
		t.Fatal("read error permitted consumption")
	}
}

func TestIncludedCreditAndOptIn(t *testing.T) {
	s := &Service{Stripe: &Stripe{}, MinimumUSD: 5}
	b := domain.WorkspaceBilling{StripeCustomerID: "customer", PaymentMethod: &domain.PaymentMethod{}, CapUSD: 25}
	if s.spendingDecision(b, 0).Blocked {
		t.Fatal("minimum consumed its own included credit")
	}
	if !s.spendingDecision(b, 5).Blocked {
		t.Fatal("default silently permits overages")
	}
	b.AllowOverages = true
	if s.spendingDecision(b, 5).Blocked || !s.spendingDecision(b, 25).Blocked {
		t.Fatal("overage opt-in must use the owner cap")
	}
}
func TestEveryAllowedAllocationHasAPrice(t *testing.T) {
	prices := UnitPrices(DefaultRates())
	for _, tier := range domain.Tiers {
		for cpu, memories := range domain.SizesFor(tier) {
			if prices[fmt.Sprintf("compute/%s/%d", tier, cpu)] <= 0 {
				t.Fatalf("unpriced CPU %s/%d", tier, cpu)
			}
			last := 0.0
			for _, memory := range memories {
				p := prices[fmt.Sprintf("compute/%s/%d/%d", tier, cpu, memory)]
				if p <= last {
					t.Fatalf("memory must carry an increasing price %s/%d/%d", tier, cpu, memory)
				}
				last = p
			}
		}
	}
}
