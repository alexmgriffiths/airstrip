package billing

import (
	"airstrip/api/internal/domain"
	"context"
	"fmt"
	"time"
)

// First paid contract: allocated compute plus a monthly usage credit. These
// separately bounded categories remain included until their pricing is enabled
// with complete, validated attribution. Monetary overages do not remove their
// safety ceilings.
var IncludedAllowances = map[string]float64{
	"build_seconds":        1800,
	"function_requests":    100000,
	"function_gb_seconds":  20000,
	"transfer_bytes":       10 * 1024 * 1024 * 1024,
	"storage_byte_seconds": 1024 * 1024 * 1024 * 31 * 24 * 3600,
	"job_vcpu_seconds":     3600,
}

func (s *Service) allowanceDecision(ctx context.Context, ws string) (Decision, error) {
	if s.CollectionEnabled {
		if freshness, ok := s.Store.(interface {
			UsageFreshness(context.Context, string) ([]domain.UsageFreshness, error)
		}); ok {
			sources, err := freshness.UsageFreshness(ctx, ws)
			if err != nil {
				return Decision{}, err
			}
			for _, source := range sources {
				if source.Status == "stale" {
					return Decision{Blocked: true, Reason: "usage_stale", Message: "Usage reporting needs reconciliation before additional consumption is allowed."}, nil
				}
			}
		}
	}
	ledger, ok := s.Store.(interface {
		UsageLines(context.Context, string, time.Time, time.Time) ([]domain.UsageLine, error)
	})
	if !ok {
		return Decision{}, nil
	}
	from, to := MonthBounds(s.now())
	lines, err := ledger.UsageLines(ctx, ws, from, to)
	if err != nil {
		return Decision{}, err
	}
	for _, line := range lines {
		limit, ok := IncludedAllowances[line.Metric]
		if ok && line.Quantity >= limit {
			return Decision{Blocked: true, Reason: "allowance", Message: fmt.Sprintf("This workspace reached its included %s allowance. This category currently has a fixed safety limit, including when monetary overages are enabled.", line.Metric)}, nil
		}
	}
	return Decision{}, nil
}
