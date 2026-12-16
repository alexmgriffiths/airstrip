package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

type InvoiceStore interface {
	GetInvoice(context.Context, string) (domain.Invoice, error)
	BillingWorkspaces(context.Context) ([]domain.WorkspaceBilling, error)
	FreezeInvoice(context.Context, string, string, time.Time, time.Time, time.Time, float64) (domain.Invoice, error)
	SaveInvoice(context.Context, domain.Invoice) error
	ListInvoices(context.Context, string) ([]domain.Invoice, error)
	InvoiceByStripeID(context.Context, string) (domain.Invoice, error)
	ApplyInvoiceWebhook(context.Context, string, domain.Invoice) error
	HasPaymentDebt(context.Context, string) (bool, error)
	WithWorkerLock(context.Context, string, func(context.Context) error) error
}
type RemoteInvoice struct {
	ID        string            `json:"id"`
	Customer  string            `json:"customer"`
	Status    string            `json:"status"`
	AmountDue int64             `json:"amount_due"`
	HostedURL string            `json:"hosted_invoice_url"`
	Attempted bool              `json:"attempted"`
	Metadata  map[string]string `json:"metadata"`
	Lines     struct {
		Data []struct {
			Amount   int64             `json:"amount"`
			Metadata map[string]string `json:"metadata"`
		} `json:"data"`
		HasMore bool `json:"has_more"`
	} `json:"lines"`
}

func (s *Stripe) GetInvoice(ctx context.Context, id string) (RemoteInvoice, error) {
	var out RemoteInvoice
	err := s.do(ctx, "GET", "/v1/invoices/"+url.PathEscape(id), nil, "", &out)
	return out, err
}

// Find before create, even when retrying beyond Stripe's idempotency window.
func (s *Stripe) FindInvoice(ctx context.Context, customer, id string) (RemoteInvoice, error) {
	after := ""
	for {
		q := url.Values{"customer": {customer}, "limit": {"100"}}
		if after != "" {
			q.Set("starting_after", after)
		}
		var out struct {
			Data    []RemoteInvoice `json:"data"`
			HasMore bool            `json:"has_more"`
		}
		if err := s.do(ctx, "GET", "/v1/invoices?"+q.Encode(), nil, "", &out); err != nil {
			return RemoteInvoice{}, err
		}
		for _, i := range out.Data {
			if i.Metadata["airstrip_invoice"] == id {
				return i, nil
			}
		}
		if !out.HasMore || len(out.Data) == 0 {
			return RemoteInvoice{}, nil
		}
		after = out.Data[len(out.Data)-1].ID
	}
}
func (s *Stripe) CreateInvoice(ctx context.Context, i domain.Invoice) (RemoteInvoice, error) {
	form := url.Values{"customer": {i.CustomerID}, "collection_method": {"charge_automatically"}, "auto_advance": {"false"}, "pending_invoice_items_behavior": {"exclude"}, "metadata[airstrip_invoice]": {i.ID}, "metadata[workspace_id]": {i.WorkspaceID}, "description": {"Airstrip usage for " + i.PeriodStart.Format("January 2006")}}
	var out RemoteInvoice
	err := s.post(ctx, "/v1/invoices", form, "invoice/"+i.ID, &out)
	return out, err
}
func remoteStatus(i RemoteInvoice) string {
	if i.Status == "open" && i.Attempted {
		return "payment_failed"
	}
	return i.Status
}
func (s *Service) SyncInvoice(ctx context.Context, i domain.Invoice) error {
	st, ok := s.Store.(InvoiceStore)
	if !ok {
		return errors.New("invoice persistence unavailable")
	}
	return st.WithWorkerLock(ctx, "invoice/"+i.ID, func(ctx context.Context) (syncErr error) {
		defer func() {
			if syncErr != nil {
				i.LastError = syncErr.Error()
				_ = st.SaveInvoice(ctx, i)
			}
		}()
		// Refresh local state after acquiring ownership; another replica may have completed it.
		var err error
		i, err = st.GetInvoice(ctx, i.ID)
		if err != nil {
			return err
		}
		if i.AmountCents == 0 && i.StripeID == "" {
			i.Status = "paid"
			return st.SaveInvoice(ctx, i)
		}
		var remote RemoteInvoice
		if i.StripeID == "" {
			remote, err = s.Stripe.FindInvoice(ctx, i.CustomerID, i.ID)
			if err != nil {
				return err
			}
			if remote.ID == "" {
				remote, err = s.Stripe.CreateInvoice(ctx, i)
				if err != nil {
					return err
				}
			}
			i.StripeID = remote.ID
			if i.StripeID == "" {
				return errors.New("Stripe returned no invoice ID")
			}
			if err := st.SaveInvoice(ctx, i); err != nil {
				return err
			}
		}
		remote, err = s.Stripe.GetInvoice(ctx, i.StripeID)
		if err != nil {
			return err
		}
		if remote.Customer != i.CustomerID || remote.Metadata["airstrip_invoice"] != i.ID {
			return errors.New("Stripe invoice ownership mismatch")
		}
		if remote.Status == "draft" {
			if remote.Lines.HasMore {
				return errors.New("unexpected paginated invoice lines; manual reconciliation required")
			}
			found := false
			for _, line := range remote.Lines.Data {
				if line.Metadata["airstrip_invoice"] == i.ID {
					if found || line.Amount != i.AmountCents {
						return errors.New("invoice line amount mismatch")
					}
					found = true
				} else {
					return errors.New("unexpected invoice line; refusing to finalize")
				}
			}
			if !found {
				form := url.Values{"customer": {i.CustomerID}, "invoice": {i.StripeID}, "currency": {"usd"}, "amount": {strconv.FormatInt(i.AmountCents, 10)}, "description": {"Usage and monthly minimum"}, "metadata[airstrip_invoice]": {i.ID}, "period[start]": {strconv.FormatInt(i.PeriodStart.Unix(), 10)}, "period[end]": {strconv.FormatInt(i.PeriodEnd.Unix(), 10)}}
				if err := s.Stripe.post(ctx, "/v1/invoiceitems", form, "invoice-line/"+i.ID, nil); err != nil {
					return err
				}
			}
			verified, err := s.Stripe.GetInvoice(ctx, i.StripeID)
			if err != nil {
				return err
			}
			if verified.Customer != i.CustomerID || verified.Metadata["airstrip_invoice"] != i.ID || verified.Lines.HasMore || len(verified.Lines.Data) != 1 || verified.Lines.Data[0].Amount != i.AmountCents || verified.Lines.Data[0].Metadata["airstrip_invoice"] != i.ID {
				return errors.New("invoice changed before finalization")
			}
			if err := s.Stripe.post(ctx, "/v1/invoices/"+url.PathEscape(i.StripeID)+"/finalize", url.Values{"auto_advance": {"true"}}, "invoice-finalize/"+i.ID, &remote); err != nil {
				return err
			}
		}
		i.Status, i.HostedURL, i.LastError = remoteStatus(remote), remote.HostedURL, ""
		return st.SaveInvoice(ctx, i)
	})
}

// Collect closes complete months after a two-day provider reporting window.
// It retries existing records first and carries late usage into the next invoice.
func (s *Service) Collect(ctx context.Context) error {
	if !s.CollectionEnabled || !s.Configured() {
		return nil
	}
	st, ok := s.Store.(InvoiceStore)
	if !ok {
		return errors.New("invoice persistence unavailable")
	}
	if s.CollectionStart.IsZero() {
		return errors.New("billing collection requires an explicit start date")
	}
	workspaces, err := st.BillingWorkspaces(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, b := range workspaces {
		if b.Exempt || b.StripeCustomerID == "" || b.BillingStartedAt == nil {
			continue
		}
		old, err := st.ListInvoices(ctx, b.WorkspaceID)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, i := range old {
			if i.Status != "paid" && i.Status != "void" && i.Status != "uncollectible" {
				if err := s.SyncInvoice(ctx, i); err != nil {
					failures = append(failures, err)
				}
			}
		}
		start := s.CollectionStart
		if b.BillingStartedAt.After(start) {
			start = *b.BillingStartedAt
		}
		from, _ := MonthBounds(start)
		for to := from.AddDate(0, 1, 0); !to.Add(48 * time.Hour).After(s.now()); from, to = to, to.AddDate(0, 1, 0) {
			if b.CancelledAt != nil && !b.CancelledAt.After(from) {
				pending := false
				if ledger, ok := s.Store.(interface {
					HasUnbilledUsage(context.Context, string, time.Time, time.Time) (bool, error)
				}); ok {
					pending, err = ledger.HasUnbilledUsage(ctx, b.WorkspaceID, start, to)
					if err != nil {
						failures = append(failures, err)
						break
					}
				}
				if !pending {
					break
				}
			}
			i, err := st.FreezeInvoice(ctx, b.WorkspaceID, b.StripeCustomerID, from, to, start, s.MinimumUSD)
			if err == nil {
				err = s.SyncInvoice(ctx, i)
			}
			if err != nil {
				failures = append(failures, err)
				break
			}
		}
	}
	return errors.Join(failures...)
}

// VerifyWebhook authenticates the exact raw body and bounds replay age. Durable
// event IDs deduplicate legitimate Stripe retries independently of signatures.
func VerifyWebhook(raw []byte, header, secret string, now time.Time) error {
	if secret == "" {
		return errors.New("Stripe webhook secret is not configured")
	}
	var stamp string
	var sigs []string
	for _, field := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(field), "=")
		if !ok {
			continue
		}
		if k == "t" {
			if stamp != "" {
				return errors.New("duplicate signature timestamp")
			}
			stamp = v
		}
		if k == "v1" {
			sigs = append(sigs, v)
		}
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return errors.New("invalid signature timestamp")
	}
	delta := now.Sub(time.Unix(seconds, 0))
	if delta > 5*time.Minute || delta < -5*time.Minute {
		return errors.New("expired signature")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(stamp + "."))
	_, _ = mac.Write(raw)
	for _, sig := range sigs {
		bytes, err := hex.DecodeString(sig)
		if err == nil && hmac.Equal(mac.Sum(nil), bytes) {
			return nil
		}
	}
	return errors.New("invalid Stripe signature")
}
func (s *Service) HandleWebhook(ctx context.Context, raw []byte, header string) error {
	if err := VerifyWebhook(raw, header, s.WebhookSecret, s.now()); err != nil {
		return err
	}
	var e struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID string `json:"id"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return err
	}
	if e.ID == "" {
		return errors.New("webhook has no event ID")
	}
	switch e.Type {
	case "invoice.paid", "invoice.payment_failed", "invoice.payment_action_required", "invoice.finalized", "invoice.voided", "invoice.marked_uncollectible":
	default:
		return nil
	}
	st, ok := s.Store.(InvoiceStore)
	if !ok {
		return errors.New("invoice persistence unavailable")
	}
	i, err := st.InvoiceByStripeID(ctx, e.Data.Object.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			remote, lookupErr := s.Stripe.GetInvoice(ctx, e.Data.Object.ID)
			if lookupErr != nil {
				return lookupErr
			}
			if remote.Metadata["airstrip_invoice"] == "" {
				return nil
			}
		}
		return fmt.Errorf("invoice has not been reconciled: %w", err)
	}
	err = st.WithWorkerLock(ctx, "invoice/"+i.ID, func(ctx context.Context) error {
		current, err := s.Stripe.GetInvoice(ctx, i.StripeID)
		if err != nil {
			return err
		}
		if current.Customer != i.CustomerID || current.Metadata["airstrip_invoice"] != i.ID {
			return errors.New("webhook invoice ownership mismatch")
		}
		i.Status, i.HostedURL = remoteStatus(current), current.HostedURL
		return st.ApplyInvoiceWebhook(ctx, e.ID, i)
	})
	if err != nil {
		return err
	}
	if i.Status == "payment_failed" || i.Status == "uncollectible" {
		return s.withWorkspaceLock(ctx, i.WorkspaceID, func(ctx context.Context) error {
			b, err := s.Store.GetWorkspaceBilling(ctx, i.WorkspaceID)
			if err != nil {
				return err
			}
			if b.Exempt {
				return nil
			}
			if enforcer, ok := s.Store.(EnforcementStore); ok {
				if err := enforcer.SetBillingSuspension(ctx, i.WorkspaceID, "payment_failed"); err != nil {
					return err
				}
			}
			if s.ControlWorkloads != nil {
				return s.ControlWorkloads(ctx, i.WorkspaceID, true)
			}
			return nil
		})
	}
	if i.Status == "paid" {
		return s.withWorkspaceLock(ctx, i.WorkspaceID, func(ctx context.Context) error {
			b, err := s.Store.GetWorkspaceBilling(ctx, i.WorkspaceID)
			if err != nil {
				return err
			}
			if b.SuspendedReason != "payment_failed" {
				return nil
			}
			reason, err := s.eligibility(ctx, b)
			if err != nil {
				return err
			}
			if reason != "" {
				return nil
			}
			if enforcer, ok := s.Store.(EnforcementStore); ok {
				if err := enforcer.RequestBillingResume(ctx, i.WorkspaceID); err != nil {
					return err
				}
				if s.ControlWorkloads != nil {
					if err := s.ControlWorkloads(ctx, i.WorkspaceID, false); err != nil {
						return err
					}
				}
				return enforcer.SetBillingSuspension(ctx, i.WorkspaceID, "")
			}
			return nil
		})
	}
	return nil
}
