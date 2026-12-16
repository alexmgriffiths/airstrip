package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"airstrip/api/internal/domain"
	"github.com/jackc/pgx/v5"
)

const invoiceCols = `id,workspace_id,period_start,period_end,customer_id,amount_cents,lines,stripe_id,status,hosted_url,last_error,created_at`

func scanInvoice(row interface{ Scan(...any) error }) (domain.Invoice, error) {
	var i domain.Invoice
	var lines []byte
	err := row.Scan(&i.ID, &i.WorkspaceID, &i.PeriodStart, &i.PeriodEnd, &i.CustomerID, &i.AmountCents, &lines, &i.StripeID, &i.Status, &i.HostedURL, &i.LastError, &i.CreatedAt)
	if err == nil {
		err = json.Unmarshal(lines, &i.Lines)
	}
	return i, wrapNotFound(err)
}
func (s *Store) BillingWorkspaces(ctx context.Context) ([]domain.WorkspaceBilling, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM workspaces ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]domain.WorkspaceBilling, 0, len(ids))
	for _, id := range ids {
		b, err := s.GetWorkspaceBilling(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}
func (s *Store) FreezeInvoice(ctx context.Context, ws, customer string, from, to, collectionStart time.Time, minimum float64) (domain.Invoice, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return domain.Invoice{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "invoice/"+ws); err != nil {
		return domain.Invoice{}, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_invoices WHERE workspace_id=$1 AND period_start=$2)`, ws, from).Scan(&exists); err != nil {
		return domain.Invoice{}, err
	}
	if exists {
		return scanInvoice(tx.QueryRow(ctx, `SELECT `+invoiceCols+` FROM billing_invoices WHERE workspace_id=$1 AND period_start=$2`, ws, from))
	}
	// Unbilled late arrivals become explicit adjustments on the next invoice.
	rows, err := tx.Query(ctx, `SELECT metric,sum(quantity)::float8,(sum(amount_micro_usd)/1000000)::float8,bool_or(micro_usd_per_unit=0) FROM usage_events WHERE workspace_id=$1 AND metric<>'app_seconds' AND billable AND invoice_id IS NULL AND occurred_at>=$2 AND occurred_at<$3 GROUP BY metric ORDER BY metric`, ws, collectionStart, to)
	if err != nil {
		return domain.Invoice{}, err
	}
	lines := []domain.UsageLine{}
	for rows.Next() {
		var l domain.UsageLine
		if err := rows.Scan(&l.Metric, &l.Quantity, &l.AmountUSD, &l.Unpriced); err != nil {
			rows.Close()
			return domain.Invoice{}, err
		}
		lines = append(lines, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return domain.Invoice{}, err
	}
	raw, _ := json.Marshal(lines)
	id := NewID()
	if _, err := tx.Exec(ctx, `WITH months AS (
 SELECT $3::timestamptz AS month UNION
 SELECT date_trunc('month',occurred_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' FROM usage_events
 WHERE workspace_id=$2 AND billable AND invoice_id IS NULL AND occurred_at>=$8 AND occurred_at<$4
 ), totals AS (
 SELECT m.month,greatest(authorized_month_usage($2,greatest(m.month,$8),m.month+interval '1 month'),
 CASE WHEN EXISTS(SELECT 1 FROM usage_events WHERE workspace_id=$2 AND billable AND metric='app_seconds' AND quantity>0 AND occurred_at>=greatest(m.month,$8) AND occurred_at<m.month+interval '1 month') THEN $6::numeric*1000000 ELSE 0 END) AS amount
 FROM months m
 ), due AS (
 SELECT t.month,t.amount,greatest(t.amount-coalesce(c.amount_micro_usd,0),0) AS owed
 FROM totals t LEFT JOIN billing_month_charges c ON c.workspace_id=$2 AND c.period_start=t.month
 ), reserve AS (
 INSERT INTO billing_month_charges(workspace_id,period_start,amount_micro_usd) SELECT $2,month,amount FROM due
 ON CONFLICT(workspace_id,period_start) DO UPDATE SET amount_micro_usd=greatest(billing_month_charges.amount_micro_usd,EXCLUDED.amount_micro_usd)
 )
 INSERT INTO billing_invoices(id,workspace_id,period_start,period_end,customer_id,amount_cents,lines)
 SELECT $1,$2,$3,$4,$5,round(coalesce(sum(owed),0)/10000)::bigint,$7 FROM due`, id, ws, from, to, customer, minimum, raw, collectionStart); err != nil {
		return domain.Invoice{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE usage_events SET invoice_id=$1 WHERE workspace_id=$2 AND billable AND invoice_id IS NULL AND occurred_at>=$3 AND occurred_at<$4`, id, ws, collectionStart, to); err != nil {
		return domain.Invoice{}, err
	}
	i, err := scanInvoice(tx.QueryRow(ctx, `SELECT `+invoiceCols+` FROM billing_invoices WHERE id=$1`, id))
	if err != nil {
		return i, err
	}

	var listed float64
	for _, line := range i.Lines {
		listed += line.AmountUSD
	}
	adjustment := float64(i.AmountCents)/100 - listed
	if math.Abs(adjustment) > .0000001 {
		metric := "minimum_and_rounding"
		if adjustment < 0 {
			metric = "included_credit_spending_limit_and_rounding"
		}
		i.Lines = append(i.Lines, domain.UsageLine{Metric: metric, Quantity: 1, AmountUSD: adjustment})
		raw, _ := json.Marshal(i.Lines)
		if _, err := tx.Exec(ctx, `UPDATE billing_invoices SET lines=$2 WHERE id=$1`, i.ID, raw); err != nil {
			return i, err
		}
	}
	return i, tx.Commit(ctx)
}
func (s *Store) SaveInvoice(ctx context.Context, i domain.Invoice) error {
	_, err := s.pool.Exec(ctx, `UPDATE billing_invoices SET stripe_id=$2,status=$3,hosted_url=$4,last_error=$5,updated_at=now() WHERE id=$1`, i.ID, i.StripeID, i.Status, i.HostedURL, i.LastError)
	return err
}
func (s *Store) ListInvoices(ctx context.Context, ws string) ([]domain.Invoice, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+invoiceCols+` FROM billing_invoices WHERE workspace_id=$1 ORDER BY period_start DESC`, ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Invoice{}
	for rows.Next() {
		i, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}
func (s *Store) InvoiceByStripeID(ctx context.Context, id string) (domain.Invoice, error) {
	return scanInvoice(s.pool.QueryRow(ctx, `SELECT `+invoiceCols+` FROM billing_invoices WHERE stripe_id=$1`, id))
}
func (s *Store) HasPaymentDebt(ctx context.Context, ws string) (bool, error) {
	var debt bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing_invoices WHERE workspace_id=$1 AND status IN ('payment_failed','uncollectible'))`, ws).Scan(&debt)
	return debt, err
}
func (s *Store) ApplyInvoiceWebhook(ctx context.Context, eventID string, i domain.Invoice) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO billing_webhook_events(id,stripe_invoice_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, eventID, i.StripeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	// All callers retrieve current provider state under the same invoice lock.
	if _, err := tx.Exec(ctx, `UPDATE billing_invoices SET status=$2,hosted_url=$3,last_error=$4,updated_at=now() WHERE id=$1`, i.ID, i.Status, i.HostedURL, i.LastError); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) SetBillingSuspension(ctx context.Context, ws, reason string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO workspace_billing(workspace_id,suspended_reason,suspended_at) VALUES($1,$2,CASE WHEN $2='' THEN NULL ELSE now() END)
 ON CONFLICT(workspace_id) DO UPDATE SET suspended_reason=$2,suspended_at=CASE WHEN $2='' THEN NULL ELSE coalesce(workspace_billing.suspended_at,now()) END,resume_requested=false,updated_at=now()`, ws, reason)
	return err
}
func (s *Store) RequestBillingResume(ctx context.Context, ws string) error {
	_, err := s.pool.Exec(ctx, `UPDATE workspace_billing SET resume_requested=true,cancelled_at=NULL,updated_at=now() WHERE workspace_id=$1`, ws)
	return err
}
func (s *Store) CancelBilling(ctx context.Context, ws string) error {
	_, err := s.pool.Exec(ctx, `UPDATE workspace_billing SET cancelled_at=coalesce(cancelled_at,now()),suspended_reason='cancelled',suspended_at=coalesce(suspended_at,now()),resume_requested=false WHERE workspace_id=$1`, ws)
	return err
}
func (s *Store) SetBillingWorkload(ctx context.Context, ws, app string, suspended bool) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO billing_workloads(app_id,workspace_id,suspended) VALUES($1,$2,$3) ON CONFLICT(app_id) DO UPDATE SET suspended=$3,updated_at=now()`, app, ws, suspended)
	return err
}
func (s *Store) BillingWorkloadSuspended(ctx context.Context, app string) (bool, error) {
	var v bool
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT suspended FROM billing_workloads WHERE app_id=$1),false)`, app).Scan(&v)
	return v, err
}

func (s *Store) GetInvoice(ctx context.Context, id string) (domain.Invoice, error) {
	return scanInvoice(s.pool.QueryRow(ctx, `SELECT `+invoiceCols+` FROM billing_invoices WHERE id=$1`, id))
}

func (s *Store) HasUnbilledUsage(ctx context.Context, ws string, from, to time.Time) (bool, error) {
	var yes bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM usage_events WHERE workspace_id=$1 AND billable AND invoice_id IS NULL AND occurred_at>=$2 AND occurred_at<$3 AND quantity>0)`, ws, from, to).Scan(&yes)
	return yes, err
}

// The deletion guard must distinguish estimate-only usage from an enabled
// collection contract. The initial collection boundary remains immutable.
func (s *Store) ConfigureCollectionStart(ctx context.Context, start time.Time) error {
	if start.IsZero() {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('billing/contract',0))`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO billing_collection_config(singleton,starts_at) VALUES(true,$1) ON CONFLICT DO NOTHING`, start); err != nil {
		return err
	}
	var same bool
	if err := tx.QueryRow(ctx, `SELECT starts_at=$1 FROM billing_collection_config WHERE singleton`, start).Scan(&same); err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("billing collection start is already recorded; reconcile the existing boundary before changing it")
	}
	return tx.Commit(ctx)
}
