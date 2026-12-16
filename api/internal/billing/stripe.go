// Package billing is the payment gate: a card per workspace held by
// Stripe, metered task-hours, a monthly spending cap, and the decision
// whether a workspace may create or deploy apps right now.
//
// It talks to Stripe with net/http only (form-encoded POSTs, Bearer auth,
// idempotency keys); no SDK, since the control plane holds AWS credentials
// and keeps its dependency surface deliberately small.
package billing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultStripeBase is Stripe's API origin; tests point Base at an httptest server.
const DefaultStripeBase = "https://api.stripe.com"

// Stripe is the slice of Stripe's API the gate needs.
type Stripe struct {
	Base string
	Key  string // secret key (sk_...), from SSM
	HTTP *http.Client
}

// NewStripe returns a client for the live API with a short timeout.
func NewStripe(key string) *Stripe {
	return &Stripe{Base: DefaultStripeBase, Key: key, HTTP: &http.Client{Timeout: 15 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)}}
}

// Error is what Stripe answered with. Message is Stripe's own wording,
// suitable for the person who typed the card details.
type Error struct {
	Status  int
	Type    string
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return "stripe: " + e.Message
	}
	return fmt.Sprintf("stripe: HTTP %d", e.Status)
}

// PaymentMethod is what Stripe knows about a card.
type PaymentMethod struct {
	ID       string
	Customer string
	Brand    string
	Last4    string
	ExpMonth int
	ExpYear  int
}

// CreateCustomer makes the Stripe customer for a workspace. The
// idempotency key (ws-{id}-customer) makes a retry return the same one.
func (s *Stripe) CreateCustomer(ctx context.Context, name, workspaceID, idempotencyKey string) (string, error) {
	form := url.Values{}
	form.Set("name", name)
	form.Set("metadata[workspace_id]", workspaceID)
	var out struct {
		ID string `json:"id"`
	}
	if err := s.post(ctx, "/v1/customers", form, idempotencyKey, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// CreateSetupIntent starts collecting a card for off-session charges and
// returns the client secret the browser hands to Stripe.js.
func (s *Stripe) CreateSetupIntent(ctx context.Context, customerID, idempotencyKey string) (string, error) {
	form := url.Values{}
	form.Set("customer", customerID)
	form.Set("usage", "off_session")
	form.Add("payment_method_types[]", "card")
	var out struct {
		ClientSecret string `json:"client_secret"`
	}
	if err := s.post(ctx, "/v1/setup_intents", form, idempotencyKey, &out); err != nil {
		return "", err
	}
	return out.ClientSecret, nil
}

// AttachPaymentMethod ties a confirmed payment method to the customer.
func (s *Stripe) AttachPaymentMethod(ctx context.Context, paymentMethodID, customerID, idempotencyKey string) error {
	form := url.Values{}
	form.Set("customer", customerID)
	return s.post(ctx, "/v1/payment_methods/"+url.PathEscape(paymentMethodID)+"/attach", form, idempotencyKey, nil)
}

// SetDefaultPaymentMethod makes the card the one invoices charge.
func (s *Stripe) SetDefaultPaymentMethod(ctx context.Context, customerID, paymentMethodID, idempotencyKey string) error {
	form := url.Values{}
	form.Set("invoice_settings[default_payment_method]", paymentMethodID)
	return s.post(ctx, "/v1/customers/"+url.PathEscape(customerID), form, idempotencyKey, nil)
}

// GetPaymentMethod reads the card's brand, last four and expiry.
func (s *Stripe) GetPaymentMethod(ctx context.Context, paymentMethodID string) (PaymentMethod, error) {
	var out struct {
		ID       string `json:"id"`
		Customer string `json:"customer"`
		Card     struct {
			Brand    string `json:"brand"`
			Last4    string `json:"last4"`
			ExpMonth int    `json:"exp_month"`
			ExpYear  int    `json:"exp_year"`
		} `json:"card"`
	}
	if err := s.do(ctx, http.MethodGet, "/v1/payment_methods/"+url.PathEscape(paymentMethodID), nil, "", &out); err != nil {
		return PaymentMethod{}, err
	}
	return PaymentMethod{ID: out.ID, Customer: out.Customer, Brand: out.Card.Brand, Last4: out.Card.Last4, ExpMonth: out.Card.ExpMonth, ExpYear: out.Card.ExpYear}, nil
}

func (s *Stripe) post(ctx context.Context, path string, form url.Values, idempotencyKey string, out any) error {
	return s.do(ctx, http.MethodPost, path, form, idempotencyKey, out)
}

func (s *Stripe) do(ctx context.Context, method, path string, form url.Values, idempotencyKey string, out any) error {
	if s.Key == "" {
		return errors.New("stripe: no secret key")
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	base := s.Base
	if base == "" {
		base = DefaultStripeBase
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("stripe: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("stripe: read response: %w", err)
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return &Error{Status: resp.StatusCode, Type: e.Error.Type, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("stripe: decode response: %w", err)
		}
	}
	return nil
}

// randomKey is an idempotency key for a request that must never be
// coalesced with an earlier one (a new SetupIntent each time).
func randomKey(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + "-" + hex.EncodeToString(b)
}
