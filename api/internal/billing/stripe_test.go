package billing

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// stripeCall is one request the fake Stripe saw.
type stripeCall struct {
	Method, Path, Auth, Idem, ContentType string
	Form                                  url.Values
}

func fakeStripe(t *testing.T, status int, body string) (*Stripe, *[]stripeCall) {
	t.Helper()
	return fakeStripeMulti(t, func(stripeCall) (int, string) { return status, body })
}

// fakeStripeMulti answers each request from respond and records every call.
func fakeStripeMulti(t *testing.T, respond func(stripeCall) (int, string)) (*Stripe, *[]stripeCall) {
	t.Helper()
	var calls []stripeCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		c := stripeCall{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Idem: r.Header.Get("Idempotency-Key"), ContentType: r.Header.Get("Content-Type"), Form: form}
		calls = append(calls, c)
		status, body := respond(c)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Stripe{Base: srv.URL, Key: "sk_test_123", HTTP: srv.Client()}, &calls
}

func TestStripeCreateCustomer(t *testing.T) {
	s, calls := fakeStripe(t, 200, `{"id":"cus_1"}`)
	id, err := s.CreateCustomer(context.Background(), "Acme", "ws1", "ws-ws1-customer")
	if err != nil || id != "cus_1" {
		t.Fatalf("CreateCustomer: %q %v", id, err)
	}
	c := (*calls)[0]
	if c.Method != "POST" || c.Path != "/v1/customers" || c.Auth != "Bearer sk_test_123" || c.Idem != "ws-ws1-customer" || c.ContentType != "application/x-www-form-urlencoded" {
		t.Fatalf("request: %+v", c)
	}
	if c.Form.Get("name") != "Acme" || c.Form.Get("metadata[workspace_id]") != "ws1" {
		t.Fatalf("form: %v", c.Form)
	}
}

func TestStripeSetupIntent(t *testing.T) {
	s, calls := fakeStripe(t, 200, `{"id":"seti_1","client_secret":"seti_1_secret_x"}`)
	secret, err := s.CreateSetupIntent(context.Background(), "cus_1", "ws-ws1-setup-abc")
	if err != nil || secret != "seti_1_secret_x" {
		t.Fatalf("CreateSetupIntent: %q %v", secret, err)
	}
	c := (*calls)[0]
	if c.Path != "/v1/setup_intents" || c.Idem != "ws-ws1-setup-abc" {
		t.Fatalf("request: %+v", c)
	}
	if c.Form.Get("customer") != "cus_1" || c.Form.Get("usage") != "off_session" || c.Form["payment_method_types[]"][0] != "card" {
		t.Fatalf("form: %v", c.Form)
	}
}

func TestStripeAttachAndDefault(t *testing.T) {
	s, calls := fakeStripe(t, 200, `{"id":"pm_1"}`)
	ctx := context.Background()
	if err := s.AttachPaymentMethod(ctx, "pm_1", "cus_1", "idem-attach"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDefaultPaymentMethod(ctx, "cus_1", "pm_1", "idem-default"); err != nil {
		t.Fatal(err)
	}
	attach, def := (*calls)[0], (*calls)[1]
	if attach.Method != "POST" || attach.Path != "/v1/payment_methods/pm_1/attach" || attach.Form.Get("customer") != "cus_1" || attach.Idem != "idem-attach" {
		t.Fatalf("attach: %+v", attach)
	}
	if def.Method != "POST" || def.Path != "/v1/customers/cus_1" || def.Form.Get("invoice_settings[default_payment_method]") != "pm_1" || def.Idem != "idem-default" {
		t.Fatalf("default: %+v", def)
	}
}

func TestStripeGetPaymentMethod(t *testing.T) {
	s, calls := fakeStripe(t, 200, `{"id":"pm_1","customer":"cus_1","card":{"brand":"visa","last4":"4242","exp_month":12,"exp_year":2030}}`)
	pm, err := s.GetPaymentMethod(context.Background(), "pm_1")
	if err != nil {
		t.Fatal(err)
	}
	if pm.ID != "pm_1" || pm.Customer != "cus_1" || pm.Brand != "visa" || pm.Last4 != "4242" || pm.ExpMonth != 12 || pm.ExpYear != 2030 {
		t.Fatalf("payment method: %+v", pm)
	}
	c := (*calls)[0]
	if c.Method != "GET" || c.Path != "/v1/payment_methods/pm_1" || c.Idem != "" || c.ContentType != "" || c.Auth != "Bearer sk_test_123" {
		t.Fatalf("request: %+v", c)
	}
}

func TestStripeErrorMapping(t *testing.T) {
	s, _ := fakeStripe(t, 402, `{"error":{"type":"card_error","code":"card_declined","message":"Your card was declined."}}`)
	err := s.AttachPaymentMethod(context.Background(), "pm_1", "cus_1", "k")
	var se *Error
	if !errors.As(err, &se) {
		t.Fatalf("want *Error, got %T %v", err, err)
	}
	if se.Status != 402 || se.Type != "card_error" || se.Code != "card_declined" || se.Message != "Your card was declined." {
		t.Fatalf("error: %+v", se)
	}
	if err.Error() != "stripe: Your card was declined." {
		t.Fatalf("Error(): %q", err.Error())
	}

	// A body without Stripe's shape still yields a typed error with the status.
	s2, _ := fakeStripe(t, 500, `oops`)
	err = s2.AttachPaymentMethod(context.Background(), "pm_1", "cus_1", "k")
	if !errors.As(err, &se) || se.Status != 500 || err.Error() != "stripe: HTTP 500" {
		t.Fatalf("unshaped error: %v", err)
	}

	// No key: never even dials.
	if err := (&Stripe{Base: "http://127.0.0.1:1"}).AttachPaymentMethod(context.Background(), "pm", "cus", ""); err == nil {
		t.Fatal("expected an error without a key")
	}
}
