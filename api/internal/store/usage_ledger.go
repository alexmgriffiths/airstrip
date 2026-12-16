package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"airstrip/api/internal/domain"
)

func (s *Store) ConfigureUsagePrices(ctx context.Context, prices map[string]float64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('billing/prices',0))`); err != nil {
		return err
	}
	// Close existing spans at their old prices before changing the rate table.
	if _, err := tx.Exec(ctx, `SELECT advance_resource(id,clock_timestamp()) FROM usage_resources ORDER BY id`); err != nil {
		return err
	}
	keys := make([]string, 0, len(prices))
	for k := range prices {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, metric := range keys {
		price := prices[metric]
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
			return fmt.Errorf("invalid price for %s", metric)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO billing_prices(metric,micro_usd_per_unit) VALUES($1,$2) ON CONFLICT(metric) DO UPDATE SET micro_usd_per_unit=EXCLUDED.micro_usd_per_unit,updated_at=now()`, metric, strconv.FormatFloat(price*1e6, 'f', 12, 64)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE usage_resources r SET billable=NOT EXISTS(SELECT 1 FROM workspace_billing b WHERE b.workspace_id=r.workspace_id AND b.exempt),micro_usd_per_unit=CASE WHEN EXISTS(SELECT 1 FROM workspace_billing b WHERE b.workspace_id=r.workspace_id AND b.exempt) THEN 0 ELSE p.micro_usd_per_unit END FROM billing_prices p WHERE r.metric=p.metric`); err != nil {
		return err
	}
	// Import the legacy aggregate once, freezing the price at migration time.
	if _, err := tx.Exec(ctx, `INSERT INTO usage_events(id,workspace_id,app_id,metric,occurred_at,quantity,micro_usd_per_unit,billable)
 SELECT 'legacy/'||u.workspace_id||'/'||u.app_id||'/'||u.day||'/'||u.tier||'/'||u.cpu,u.workspace_id,u.app_id,p.metric,u.day::timestamp AT TIME ZONE 'UTC',u.task_hours*3600,CASE WHEN EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=u.workspace_id AND exempt) THEN 0 ELSE p.micro_usd_per_unit END,NOT EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=u.workspace_id AND exempt)
 FROM usage_hours u JOIN billing_prices p ON p.metric='compute/'||u.tier||'/'||u.cpu ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RecordUsage(ctx context.Context, e domain.UsageEvent) error {
	if e.ID == "" || len(e.ID) > 512 || e.WorkspaceID == "" || e.AppID == "" || e.Metric == "" || e.OccurredAt.IsZero() || e.Quantity < 0 || math.IsNaN(e.Quantity) || math.IsInf(e.Quantity, 0) {
		return fmt.Errorf("invalid usage event")
	}
	metadata, err := json.Marshal(e.Metadata)
	if err != nil {
		return err
	}
	// All importers use a priced/explicitly-unpriced metric registered by the
	// operator. Unknown measurements must not silently disappear from invoices.
	tag, err := s.pool.Exec(ctx, `INSERT INTO usage_events(id,workspace_id,app_id,metric,occurred_at,quantity,micro_usd_per_unit,metadata,billable)
 SELECT $1,$2,$3,$4,$5,$6,CASE WHEN coalesce((SELECT exempt FROM billing_exemption_history WHERE workspace_id=$2 AND effective_at<=$5 ORDER BY effective_at DESC LIMIT 1),false) THEN 0 ELSE coalesce((SELECT h.micro_usd_per_unit FROM billing_price_history h WHERE h.metric=$4 AND h.effective_at<=$5 ORDER BY effective_at DESC LIMIT 1),0) END,$7,NOT coalesce((SELECT exempt FROM billing_exemption_history WHERE workspace_id=$2 AND effective_at<=$5 ORDER BY effective_at DESC LIMIT 1),false) FROM billing_prices p WHERE metric=$4 ON CONFLICT(id) DO NOTHING`, e.ID, e.WorkspaceID, e.AppID, e.Metric, e.OccurredAt, e.Quantity, metadata)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var same bool
		if err := s.pool.QueryRow(ctx, `SELECT workspace_id=$2 AND app_id=$3 AND metric=$4 AND occurred_at=$5 AND quantity=$6 FROM usage_events WHERE id=$1`, e.ID, e.WorkspaceID, e.AppID, e.Metric, e.OccurredAt, e.Quantity).Scan(&same); err != nil {
			return fmt.Errorf("usage metric is unregistered or event unavailable: %w", err)
		}
		if !same {
			return fmt.Errorf("%w: usage event identity reused with different data", ErrConflict)
		}
	}
	return nil
}

func (s *Store) MeterResources(ctx context.Context, at time.Time) error {
	_, err := s.pool.Exec(ctx, `SELECT advance_resource(id,$1) FROM usage_resources WHERE metered_at<$1 ORDER BY id`, at)
	return err
}
func (s *Store) SetComputeUsage(ctx context.Context, a domain.App, replicas int, at time.Time) error {
	metric, q := computeMetric(a, replicas)
	active := 0
	if replicas > 0 {
		active = 1
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT meter_resource($1,$2,$3,'app_seconds',$4,$5)`, "activity/"+a.ID, a.WorkspaceID, a.ID, active, at); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT meter_resource($1,$2,$3,$4,$5,$6)`, "compute/"+a.ID, a.WorkspaceID, a.ID, metric, q, at); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func computeMetric(a domain.App, replicas int) (string, int) {
	cpu := a.CPU
	if a.Runtime.OrDefault() == domain.RuntimeStatic || a.Kind == domain.AppKindJob {
		replicas = 0
	}
	if a.Runtime.OrDefault() == domain.RuntimeServerless {
		cpu = 0
		if a.Tier != domain.TierReliable {
			replicas = 0
		} else if replicas > 0 {
			replicas = 1
		}
	}
	if cpu > 0 && a.MemoryMB > cpu*2 {
		return fmt.Sprintf("compute/%s/%d/%d", tierOrDefault(a.Tier), cpu, a.MemoryMB), replicas
	}
	return fmt.Sprintf("compute/%s/%d", tierOrDefault(a.Tier), cpu), replicas
}
func (s *Store) UsageLines(ctx context.Context, ws string, from, to time.Time) ([]domain.UsageLine, error) {
	rows, err := s.pool.Query(ctx, `SELECT metric,sum(quantity)::float8,(sum(amount_micro_usd)/1000000)::float8,bool_or(micro_usd_per_unit=0) FROM usage_events WHERE workspace_id=$1 AND metric<>'app_seconds' AND occurred_at >= $2 AND occurred_at < $3 GROUP BY metric ORDER BY metric`, ws, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageLine{}
	for rows.Next() {
		var line domain.UsageLine
		if err := rows.Scan(&line.Metric, &line.Quantity, &line.AmountUSD, &line.Unpriced); err != nil {
			return nil, err
		}
		out = append(out, line)
	}
	return out, rows.Err()
}
func (s *Store) LedgerTotal(ctx context.Context, ws string, from, to time.Time) (float64, error) {
	var total float64
	err := s.pool.QueryRow(ctx, `SELECT coalesce(sum(amount_micro_usd)/1000000,0)::float8 FROM usage_events WHERE workspace_id=$1 AND occurred_at >= $2 AND occurred_at < $3`, ws, from, to).Scan(&total)
	return total, err
}

// Existing applied workloads start accounting at adoption, never at a guessed past time.
func (s *Store) SeedComputeUsage(ctx context.Context) error {
	apps, err := s.ListApps(ctx, "")
	if err != nil {
		return err
	}
	for _, a := range apps {
		d, err := s.LiveDeployment(ctx, a.ID)
		if err == ErrNotFound {
			continue
		}
		if err != nil {
			return err
		}
		if d.RolloutApp != nil {
			a = *d.RolloutApp
		}
		metric, q := computeMetric(a, a.Replicas)
		_, err = s.pool.Exec(ctx, `INSERT INTO usage_resources(id,workspace_id,app_id,metric,quantity,micro_usd_per_unit,metered_at,billable) SELECT $1,$2,$3,$4,CASE WHEN EXISTS(SELECT 1 FROM billing_workloads WHERE app_id=$3 AND suspended) THEN 0 ELSE $5 END,coalesce((SELECT micro_usd_per_unit FROM billing_prices WHERE metric=$4),0),clock_timestamp(),NOT EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=$2 AND exempt) ON CONFLICT DO NOTHING`, "compute/"+a.ID, a.WorkspaceID, a.ID, metric, q)

		if err != nil {
			return err
		}
		active := 0
		if a.Replicas > 0 {
			active = 1
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO usage_resources(id,workspace_id,app_id,metric,quantity,micro_usd_per_unit,metered_at,billable) SELECT $1,$2,$3,'app_seconds',CASE WHEN EXISTS(SELECT 1 FROM billing_workloads WHERE app_id=$3 AND suspended) THEN 0 ELSE $4 END,0,clock_timestamp(),NOT EXISTS(SELECT 1 FROM workspace_billing WHERE workspace_id=$2 AND exempt) ON CONFLICT DO NOTHING`, "activity/"+a.ID, a.WorkspaceID, a.ID, active); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) BillableMonth(ctx context.Context, ws string, from, to time.Time) (bool, error) {
	var active bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE workspace_id=$1 AND occurred_at>=$2 AND occurred_at<$3 AND billable AND (metric='app_seconds' AND quantity>0 OR amount_micro_usd>0)) OR EXISTS(SELECT 1 FROM usage_resources WHERE workspace_id=$1 AND metric='app_seconds' AND billable AND quantity>0 AND metered_at<$3)`, ws, from, to).Scan(&active)
	return active, err
}
