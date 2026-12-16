package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
)

// HoursPerMonth is the billing month: prices are quoted per 730 task-hours
// (24 * 365 / 12), the way Fargate's own pricing pages do.
const HoursPerMonth = 730.0

// Rates is the monthly price in USD of one always-on task, by tier and CPU
// size (256, 512, 1024), including 2 MiB of memory per CPU unit. UnitPrices
// adds a surcharge for allocations with additional memory.
type Rates map[domain.AppTier]map[int]float64

// DefaultRates are what PRICE_* fall back to. CPU size 0 on the reliable
// tier is a serverless app kept warm (PRICE_RELIABLE_SERVERLESS_USD).
func DefaultRates() Rates {
	return Rates{
		domain.TierStandard: {256: 7, 512: 15, 1024: 30},
		domain.TierReliable: {0: 11, 256: 25, 512: 50, 1024: 100},
	}
}

// RatesFromConfig builds the table from PRICE_* (defaults applied by config).
func RatesFromConfig(cfg config.Config) Rates {
	return Rates{
		domain.TierStandard: {256: float64(cfg.PriceStandard.CPU256), 512: float64(cfg.PriceStandard.CPU512), 1024: float64(cfg.PriceStandard.CPU1024)},
		domain.TierReliable: {0: float64(cfg.PriceReliableServerless), 256: float64(cfg.PriceReliable.CPU256), 512: float64(cfg.PriceReliable.CPU512), 1024: float64(cfg.PriceReliable.CPU1024)},
	}
}

// Monthly is the monthly price for a tier and CPU size. An unknown CPU
// size rounds up to the next priced one and scales above 1024; an unknown tier
// is priced as standard. CPU size 0 is a serverless app kept warm.
func (r Rates) Monthly(tier domain.AppTier, cpu int) float64 {
	byCPU, ok := r[tier]
	if !ok {
		byCPU = r[domain.TierStandard]
	}
	switch {
	case cpu == 0:
		return byCPU[0]
	case cpu <= 256:
		return byCPU[256]
	case cpu <= 512:
		return byCPU[512]
	default:
		return byCPU[1024] * math.Ceil(float64(cpu)/1024)
	}
}

// Cost is what hours of one task cost: hours * monthly / 730.
func (r Rates) Cost(hours float64, tier domain.AppTier, cpu int) float64 {
	return hours * r.Monthly(tier, cpu) / HoursPerMonth
}

// UsageStore is what the month's total is read from.
type UsageStore interface {
	SumUsage(ctx context.Context, workspaceID string, from, to time.Time) ([]domain.UsageSummary, error)
}

// MonthBounds is the calendar month (UTC) that contains now: [from, to).
func MonthBounds(now time.Time) (from, to time.Time) {
	now = now.UTC()
	from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return from, from.AddDate(0, 1, 0)
}

// MonthToDate is the workspace's spend so far this calendar month (UTC):
// every metered task-hour at its rate, and never less than the
// workspace-month minimum. The minimum is applied here, so what the
// Billing page shows is what the month will cost at least.
func MonthToDate(ctx context.Context, st UsageStore, rates Rates, minimumUSD float64, workspaceID string, now time.Time) (float64, error) {
	from, to := MonthBounds(now)
	if ledger, ok := st.(interface {
		LedgerTotal(context.Context, string, time.Time, time.Time) (float64, error)
	}); ok {
		total, err := ledger.LedgerTotal(ctx, workspaceID, from, to)
		if err != nil {
			return 0, err
		}
		if activity, ok := st.(interface {
			BillableMonth(context.Context, string, time.Time, time.Time) (bool, error)
		}); ok {
			active, err := activity.BillableMonth(ctx, workspaceID, from, to)
			if err != nil {
				return 0, err
			}
			if !active {
				minimumUSD = 0
			}
		}
		return max(total, minimumUSD), nil
	}
	rows, err := st.SumUsage(ctx, workspaceID, from, to)
	if err != nil {
		return 0, err
	}
	var sum float64
	for _, u := range rows {
		sum += rates.Cost(u.Hours, u.Tier, u.CPU)
	}
	if sum < minimumUSD {
		sum = minimumUSD
	}
	return sum, nil
}

// UnitPrices uses seconds for compute and explicit units for provider metrics.
// Additional usage is visible but unpriced until the operator supplies rates.
func UnitPrices(rates Rates) map[string]float64 {
	prices := map[string]float64{"app_seconds": 0, "build_seconds": 0, "function_requests": 0, "function_duration_seconds": 0, "function_gb_seconds": 0, "transfer_bytes": 0, "storage_byte_seconds": 0, "job_vcpu_seconds": 0}
	for tier, sizes := range rates {
		for cpu, monthly := range sizes {
			prices[fmt.Sprintf("compute/%s/%d", tier, cpu)] = monthly / HoursPerMonth / 3600
		}
		for cpu, memories := range domain.SizesFor(tier) {
			base := rates.Monthly(tier, cpu)
			prices[fmt.Sprintf("compute/%s/%d", tier, cpu)] = base / HoursPerMonth / 3600
			for _, memory := range memories {
				// Base sizes include 2 MiB per CPU unit. Additional allocated
				// memory carries a proportional surcharge; these remain draft rates.
				monthly := base * (1 + .25*max(0, float64(memory)/float64(cpu*2)-1))
				prices[fmt.Sprintf("compute/%s/%d/%d", tier, cpu, memory)] = monthly / HoursPerMonth / 3600
			}
		}
	}
	return prices
}

func ConfiguredUnitPrices(cfg config.Config) (map[string]float64, error) {
	prices := UnitPrices(RatesFromConfig(cfg))
	if cfg.BillingUsageRates == "" {
		return prices, nil
	}
	var overrides map[string]float64
	if err := json.Unmarshal([]byte(cfg.BillingUsageRates), &overrides); err != nil {
		return nil, fmt.Errorf("BILLING_USAGE_RATES_JSON: %w", err)
	}
	for key, value := range overrides {
		if _, ok := prices[key]; !ok || key == "app_seconds" && value != 0 || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, fmt.Errorf("invalid usage price %s", key)
		}
		if cfg.BillingCollectionEnabled && value > 0 && !strings.HasPrefix(key, "compute/") {
			return nil, fmt.Errorf("%s is included within a safety allowance in the first paid contract; provider-priced collection requires validated attribution and an updated contract", key)
		}
		prices[key] = value
	}
	return prices, nil
}
