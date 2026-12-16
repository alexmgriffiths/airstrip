package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"airstrip/api/internal/domain"
)

// tierOrDefault is the tier column value: an unset tier is standard.
func tierOrDefault(t domain.AppTier) domain.AppTier {
	if !t.Valid() {
		return domain.TierStandard
	}
	return t
}

// --- workspace billing -------------------------------------------------------

// GetWorkspaceBilling returns the workspace's billing row, or the defaults
// (no customer, no card, the default cap) when none exists yet.
func (s *Store) GetWorkspaceBilling(ctx context.Context, workspaceID string) (domain.WorkspaceBilling, error) {
	b := domain.WorkspaceBilling{WorkspaceID: workspaceID, CapUSD: domain.DefaultCapUSD}
	var pm domain.PaymentMethod
	err := s.pool.QueryRow(ctx, `SELECT stripe_customer_id, payment_method_id, payment_method_brand, payment_method_last4,
		payment_method_exp_month, payment_method_exp_year, cap_usd, exempt, updated_at, suspended_reason, suspended_at, resume_requested, billing_started_at, cancelled_at, allow_overages
		FROM workspace_billing WHERE workspace_id = $1`, workspaceID).
		Scan(&b.StripeCustomerID, &pm.ID, &pm.Brand, &pm.Last4, &pm.ExpMonth, &pm.ExpYear, &b.CapUSD, &b.Exempt, &b.UpdatedAt, &b.SuspendedReason, &b.SuspendedAt, &b.ResumeRequested, &b.BillingStartedAt, &b.CancelledAt, &b.AllowOverages)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return domain.WorkspaceBilling{}, err
	}
	if pm.ID != "" {
		b.PaymentMethod = &pm
	}
	return b, nil
}

// SetStripeCustomer records the workspace's Stripe customer id, creating
// the row with defaults when needed.
func (s *Store) SetStripeCustomer(ctx context.Context, workspaceID, customerID string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO workspace_billing (workspace_id, stripe_customer_id) VALUES ($1, $2)
		ON CONFLICT (workspace_id) DO UPDATE SET stripe_customer_id = EXCLUDED.stripe_customer_id, updated_at = now()`, workspaceID, customerID)
	return err
}

// SetPaymentMethod stores the card on file (what the Billing page shows).
func (s *Store) SetPaymentMethod(ctx context.Context, workspaceID string, pm domain.PaymentMethod) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO workspace_billing (workspace_id, payment_method_id, payment_method_brand, payment_method_last4, payment_method_exp_month, payment_method_exp_year,billing_started_at)
		VALUES ($1, $2, $3, $4, $5, $6,now())
		ON CONFLICT (workspace_id) DO UPDATE SET payment_method_id = EXCLUDED.payment_method_id, payment_method_brand = EXCLUDED.payment_method_brand,
			payment_method_last4 = EXCLUDED.payment_method_last4, payment_method_exp_month = EXCLUDED.payment_method_exp_month,
			payment_method_exp_year = EXCLUDED.payment_method_exp_year, billing_started_at=coalesce(workspace_billing.billing_started_at,now()), updated_at = now()`,
		workspaceID, pm.ID, pm.Brand, pm.Last4, pm.ExpMonth, pm.ExpYear)
	return err
}

func (s *Store) SetBillingCap(ctx context.Context, workspaceID string, capUSD int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO workspace_billing (workspace_id, cap_usd) VALUES ($1, $2)
		ON CONFLICT (workspace_id) DO UPDATE SET cap_usd = EXCLUDED.cap_usd, updated_at = now()`, workspaceID, capUSD)
	return err
}

func (s *Store) SetBillingExempt(ctx context.Context, workspaceID string, exempt bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT advance_resource(id,clock_timestamp()) FROM usage_resources WHERE workspace_id=$1 ORDER BY id`, workspaceID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_billing(workspace_id,exempt) VALUES($1,$2) ON CONFLICT(workspace_id) DO UPDATE SET exempt=$2,updated_at=clock_timestamp()`, workspaceID, exempt); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO billing_exemption_history(workspace_id,effective_at,exempt) VALUES($1,clock_timestamp(),$2)`, workspaceID, exempt); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE usage_resources r SET billable=NOT $2,micro_usd_per_unit=CASE WHEN $2 THEN 0 ELSE coalesce((SELECT micro_usd_per_unit FROM billing_prices WHERE metric=r.metric),0) END WHERE workspace_id=$1`, workspaceID, exempt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// --- usage -------------------------------------------------------------------

// AddUsageHours adds task-hours to the app's row for one day (UTC) and
// tier, creating it on first use. app_id is not a foreign key: usage
// outlives the app so the month still adds up after a deletion.
func (s *Store) AddUsageHours(ctx context.Context, workspaceID, appID string, day time.Time, tier domain.AppTier, cpu int, hours float64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO usage_hours (workspace_id, app_id, day, tier, task_hours, cpu) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id, app_id, day, tier, cpu) DO UPDATE SET task_hours = usage_hours.task_hours + EXCLUDED.task_hours`,
		workspaceID, appID, day.UTC().Format("2006-01-02"), tier, hours, cpu)
	return err
}

// SumUsage totals a workspace's task-hours by tier and CPU size for days
// in [from, to), both taken as UTC dates.
func (s *Store) SumUsage(ctx context.Context, workspaceID string, from, to time.Time) ([]domain.UsageSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT tier, cpu, sum(task_hours)::float8 FROM usage_hours
		WHERE workspace_id = $1 AND day >= $2 AND day < $3 GROUP BY tier, cpu ORDER BY tier, cpu`,
		workspaceID, from.UTC().Format("2006-01-02"), to.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageSummary{}
	for rows.Next() {
		var u domain.UsageSummary
		if err := rows.Scan(&u.Tier, &u.CPU, &u.Hours); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RecordUsageInterval inserts the interval receipt and its usage atomically.
// The receipt deliberately excludes CPU/tier: competing observations of the
// same hour may never bill twice. Aggregation preserves pricing dimensions.
func (s *Store) RecordUsageInterval(ctx context.Context, workspaceID, appID string, interval time.Time, tier domain.AppTier, cpu int, hours float64) error {
	_, err := s.pool.Exec(ctx, `WITH receipt AS (
 INSERT INTO usage_intervals (workspace_id,app_id,interval_start) VALUES ($1,$2,$3)
 ON CONFLICT DO NOTHING RETURNING 1)
 INSERT INTO usage_hours (workspace_id,app_id,day,tier,cpu,task_hours)
 SELECT $1,$2,$4,$5,$6,$7 FROM receipt
 ON CONFLICT (workspace_id,app_id,day,tier,cpu) DO UPDATE SET task_hours=usage_hours.task_hours+EXCLUDED.task_hours`,
		workspaceID, appID, interval.UTC().Truncate(time.Hour), interval.UTC().Format("2006-01-02"), tierOrDefault(tier), cpu, hours)
	return err
}
