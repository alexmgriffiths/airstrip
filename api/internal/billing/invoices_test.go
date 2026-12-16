package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

type invoiceFake struct {
	*fakeStore
	invoice domain.Invoice
	events  map[string]bool
	saveErr error
}

func (f *invoiceFake) GetInvoice(context.Context, string) (domain.Invoice, error) {
	return f.invoice, nil
}
func (f *invoiceFake) SaveInvoice(_ context.Context, i domain.Invoice) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.invoice = i
	return nil
}
func (f *invoiceFake) ListInvoices(context.Context, string) ([]domain.Invoice, error) {
	return []domain.Invoice{f.invoice}, nil
}
func (f *invoiceFake) InvoiceByStripeID(_ context.Context, id string) (domain.Invoice, error) {
	if f.invoice.StripeID != id {
		return domain.Invoice{}, store.ErrNotFound
	}
	return f.invoice, nil
}
func (f *invoiceFake) ApplyInvoiceWebhook(_ context.Context, id string, i domain.Invoice) error {
	if !f.events[id] {
		f.events[id] = true
		f.invoice = i
	}
	return nil
}
func (f *invoiceFake) HasPaymentDebt(context.Context, string) (bool, error) {
	return f.invoice.Status == "payment_failed", nil
}
func (f *invoiceFake) WithWorkerLock(ctx context.Context, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}
func (f *invoiceFake) BillingWorkspaces(context.Context) ([]domain.WorkspaceBilling, error) {
	var out []domain.WorkspaceBilling
	for _, b := range f.billing {
		out = append(out, b)
	}
	return out, nil
}
func (f *invoiceFake) FreezeInvoice(context.Context, string, string, time.Time, time.Time, time.Time, float64) (domain.Invoice, error) {
	return f.invoice, nil
}
func (f *invoiceFake) SetBillingSuspension(_ context.Context, ws, reason string) error {
	b := f.billing[ws]
	b.SuspendedReason = reason
	b.ResumeRequested = false
	f.billing[ws] = b
	return nil
}
func (f *invoiceFake) RequestBillingResume(_ context.Context, ws string) error {
	b := f.billing[ws]
	b.ResumeRequested = true
	b.CancelledAt = nil
	f.billing[ws] = b
	return nil
}
func (f *invoiceFake) CancelBilling(_ context.Context, ws string) error {
	b := f.billing[ws]
	now := time.Now()
	b.CancelledAt = &now
	b.SuspendedReason = "cancelled"
	f.billing[ws] = b
	return nil
}
func signature(raw []byte, secret string, at time.Time) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(ts + "."))
	h.Write(raw)
	return "t=" + ts + ",v1=" + hex.EncodeToString(h.Sum(nil))
}
func TestWebhookSignatures(t *testing.T) {
	now := time.Now()
	raw := []byte(`{"id":"evt"}`)
	sig := signature(raw, "secret", now)
	if err := VerifyWebhook(raw, sig, "secret", now); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		raw    []byte
		header string
		at     time.Time
	}{{[]byte(`{}`), sig, now}, {raw, sig, now.Add(6 * time.Minute)}, {raw, sig + ",t=1", now}, {raw, "t=1,v1=no", now}} {
		if VerifyWebhook(check.raw, check.header, "secret", check.at) == nil {
			t.Fatal("accepted unauthenticated payload")
		}
	}
}

func TestPaymentFailureSuspendsImmediatelyAndPaidRecoveryRetries(t *testing.T) {
	st := &invoiceFake{fakeStore: newFakeStore(), events: map[string]bool{}, invoice: domain.Invoice{ID: "local", WorkspaceID: "ws", CustomerID: "cus", StripeID: "in_1", Status: "open"}}
	st.billing["ws"] = domain.WorkspaceBilling{WorkspaceID: "ws", StripeCustomerID: "cus", PaymentMethod: &domain.PaymentMethod{ID: "card"}, CapUSD: 25}
	status := "open"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(RemoteInvoice{ID: "in_1", Customer: "cus", Status: status, Attempted: true, Metadata: map[string]string{"airstrip_invoice": "local"}})
	}))
	defer server.Close()
	fail := true
	var calls []bool
	s := &Service{Store: st, Rates: DefaultRates(), MinimumUSD: 20, Stripe: &Stripe{Base: server.URL, Key: "sk", HTTP: server.Client()}, WebhookSecret: "secret", ControlWorkloads: func(_ context.Context, _ string, paused bool) error {
		calls = append(calls, paused)
		if fail {
			return errors.New("provider unavailable")
		}
		return nil
	}}
	raw := []byte(`{"id":"failure","type":"invoice.payment_failed","data":{"object":{"id":"in_1"}}}`)
	ctx := context.Background()
	if err := s.HandleWebhook(ctx, raw, signature(raw, "secret", time.Now())); err == nil {
		t.Fatal("cloud failure not retried")
	}
	if st.billing["ws"].SuspendedReason != "payment_failed" || len(calls) != 1 || !calls[0] {
		t.Fatal("payment failure did not synchronously persist and suspend")
	}
	fail = false
	if err := s.HandleWebhook(ctx, raw, signature(raw, "secret", time.Now())); err != nil {
		t.Fatal(err)
	}
	status = "paid"
	raw = []byte(`{"id":"paid","type":"invoice.paid","data":{"object":{"id":"in_1"}}}`)
	if err := s.HandleWebhook(ctx, raw, signature(raw, "secret", time.Now())); err != nil {
		t.Fatal(err)
	}
	if st.billing["ws"].SuspendedReason != "" || calls[len(calls)-1] {
		t.Fatal("payment resolution did not recover the workload")
	}
}
func TestInvoiceLostResponsesAndWebhookOrdering(t *testing.T) {
	ctx := context.Background()
	st := &invoiceFake{fakeStore: newFakeStore(), events: map[string]bool{}, invoice: domain.Invoice{ID: "local", WorkspaceID: "ws", CustomerID: "cus", AmountCents: 500, Status: "pending", PeriodStart: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), PeriodEnd: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)}}
	var remote RemoteInvoice
	creates, items, finalizes := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/invoices":
			json.NewEncoder(w).Encode(map[string]any{"data": []RemoteInvoice{remote}, "has_more": false})
		case r.Method == "POST" && r.URL.Path == "/v1/invoices":
			creates++
			remote = RemoteInvoice{ID: "in_1", Customer: "cus", Status: "draft", Metadata: map[string]string{"airstrip_invoice": "local"}}
			w.WriteHeader(500)
			fmt.Fprint(w, `{"error":{"message":"lost create response"}}`)
		case r.Method == "GET" && r.URL.Path == "/v1/invoices/in_1":
			json.NewEncoder(w).Encode(remote)
		case r.Method == "POST" && r.URL.Path == "/v1/invoiceitems":
			items++
			r.ParseForm()
			if r.Form.Get("invoice") != "in_1" || r.Form.Get("amount") != "500" {
				t.Error("line not attached to exact invoice")
			}
			json.Unmarshal([]byte(`{"data":[{"amount":500,"metadata":{"airstrip_invoice":"local"}}]}`), &remote.Lines)
			w.WriteHeader(500)
			fmt.Fprint(w, `{"error":{"message":"lost line response"}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/invoices/in_1/finalize":
			finalizes++
			remote.Status = "open"
			json.NewEncoder(w).Encode(remote)
		default:
			t.Errorf("unexpected provider request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	svc := &Service{Store: st, Stripe: &Stripe{Base: server.URL, Key: "sk", HTTP: server.Client()}, WebhookSecret: "whsec"}
	if err := svc.SyncInvoice(ctx, st.invoice); err == nil {
		t.Fatal("create response failure not surfaced")
	}
	if err := svc.SyncInvoice(ctx, st.invoice); err == nil {
		t.Fatal("line response failure not surfaced")
	}
	if err := svc.SyncInvoice(ctx, st.invoice); err != nil {
		t.Fatal(err)
	}
	if err := svc.SyncInvoice(ctx, st.invoice); err != nil {
		t.Fatal(err)
	}
	if creates != 1 || items != 1 || finalizes != 1 {
		t.Fatalf("duplicated operations %d/%d/%d", creates, items, finalizes)
	}
	remote.Status = "paid"
	remote.Attempted = true
	raw := []byte(`{"id":"evt_old_failure","type":"invoice.payment_failed","data":{"object":{"id":"in_1"}}}`)
	for range 2 {
		if err := svc.HandleWebhook(ctx, raw, signature(raw, "whsec", time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	if st.invoice.Status != "paid" {
		t.Fatal("old webhook regressed paid state")
	}
}
func TestEnforcementRetriesAndRequiresExplicitResume(t *testing.T) {
	st := &invoiceFake{fakeStore: newFakeStore()}
	st.billing["ws"] = domain.WorkspaceBilling{WorkspaceID: "ws", CapUSD: 25}
	calls := []bool{}
	fail := true
	svc := &Service{Store: st, Stripe: &Stripe{Key: "sk"}, Rates: DefaultRates(), ControlWorkloads: func(_ context.Context, _ string, pause bool) error {
		calls = append(calls, pause)
		if fail {
			return errors.New("cloud unavailable")
		}
		return nil
	}}
	ctx := context.Background()
	if err := svc.Enforce(ctx); err == nil {
		t.Fatal("failed enforcement not surfaced")
	}
	if st.billing["ws"].SuspendedReason != "no_card" {
		t.Fatal("suspension must be persisted before cloud calls")
	}
	b := st.billing["ws"]
	b.StripeCustomerID = "cus"
	b.PaymentMethod = &domain.PaymentMethod{ID: "pm"}
	st.billing["ws"] = b
	fail = false
	if err := svc.Enforce(ctx); err != nil {
		t.Fatal(err)
	}
	if !calls[len(calls)-1] {
		t.Fatal("adding a card resumed workloads automatically")
	}
	if err := svc.Resume(ctx, "ws"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Enforce(ctx); err != nil {
		t.Fatal(err)
	}
	if calls[len(calls)-1] || st.billing["ws"].SuspendedReason != "" {
		t.Fatal("explicit eligible resume failed")
	}
}

type emptyWorkspaceStore struct{ *invoiceFake }

func (s *emptyWorkspaceStore) CountApps(context.Context, string) (int, error) { return 0, nil }
func TestNewWorkspaceDoesNotRequireResumeAfterAddingFirstCard(t *testing.T) {
	st := &emptyWorkspaceStore{&invoiceFake{fakeStore: newFakeStore()}}
	st.billing["ws"] = domain.WorkspaceBilling{WorkspaceID: "ws", CapUSD: 25}
	svc := &Service{Store: st, Stripe: &Stripe{Key: "sk"}, Rates: DefaultRates()}
	if err := svc.Enforce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st.billing["ws"].SuspendedReason != "" {
		t.Fatal("empty workspace acquired an unnecessary resume requirement")
	}
}
