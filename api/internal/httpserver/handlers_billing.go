package httpserver

// Billing: the workspace's card (held by Stripe), its monthly spending cap,
// the month so far, and the operator's exemption lever. The gate itself
// lives in internal/billing and is asked by deploy before an app is
// created or a deployment starts.

import (
	"errors"
	"io"
	"net/http"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/billing"
	"airstrip/api/internal/domain"
)

type paymentMethodJSON struct {
	Brand    string `json:"brand"`
	Last4    string `json:"last4"`
	ExpMonth int    `json:"expMonth"`
	ExpYear  int    `json:"expYear"`
}

type billingJSON struct {
	AllowOverages     bool                    `json:"allowOverages"`
	UsageUSD          float64                 `json:"usageUSD"`
	Freshness         []domain.UsageFreshness `json:"freshness"`
	Allowances        map[string]float64      `json:"allowances"`
	SuspendedReason   string                  `json:"suspendedReason,omitempty"`
	CollectionEnabled bool                    `json:"collectionEnabled"`
	Usage             []domain.UsageLine      `json:"usage"`
	Invoices          []domain.Invoice        `json:"invoices"`

	Configured     bool               `json:"configured"`
	Status         string             `json:"status"` // ok | no_card | capped | exempt
	PaymentMethod  *paymentMethodJSON `json:"paymentMethod"`
	CapUSD         int                `json:"capUSD"`
	MinimumUSD     float64            `json:"minimumUSD"`
	MonthToDateUSD float64            `json:"monthToDateUSD"`
	PublishableKey string             `json:"publishableKey"`
}

func toPaymentMethod(pm *domain.PaymentMethod) *paymentMethodJSON {
	if pm == nil {
		return nil
	}
	return &paymentMethodJSON{Brand: pm.Brand, Last4: pm.Last4, ExpMonth: pm.ExpMonth, ExpYear: pm.ExpYear}
}

func (s *Server) writeBilling(w http.ResponseWriter, r *http.Request, workspaceID string) {
	st, err := s.billing.Status(r.Context(), workspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, billingJSON{
		AllowOverages: st.AllowOverages, UsageUSD: st.UsageUSD, Freshness: st.Freshness, Allowances: st.Allowances,
		SuspendedReason: st.SuspendedReason, CollectionEnabled: st.CollectionEnabled, Usage: st.Usage, Invoices: st.Invoices,
		Configured: st.Configured, Status: st.Status, PaymentMethod: toPaymentMethod(st.PaymentMethod),
		CapUSD: st.CapUSD, MinimumUSD: st.MinimumUSD, MonthToDateUSD: st.MonthToDateUSD, PublishableKey: st.PublishableKey,
	})
}

func (s *Server) handleBillingOverages(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var body struct {
		AllowOverages *bool `json:"allowOverages"`
	}
	if err := decode(w, r, &body); err != nil || body.AllowOverages == nil {
		writeError(w, http.StatusBadRequest, "allowOverages is required")
		return
	}
	if err := s.billing.SetOverages(r.Context(), u.WorkspaceID, *body.AllowOverages); err != nil {
		s.failBilling(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorID: u.ID, ActorEmail: u.Email, Action: "billing.overages_changed", Detail: map[string]any{"allowOverages": *body.AllowOverages}})
	s.writeBilling(w, r, u.WorkspaceID)
}

func (s *Server) handleBilling(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	s.writeBilling(w, r, u.WorkspaceID)
}

// failBilling maps the billing service's errors: not configured is a 409
// naming the deployment, Stripe's own message is a 400 (the person typed
// the card), bad caps are 400.
func (s *Server) failBilling(w http.ResponseWriter, err error) {
	var stripeErr *billing.Error
	switch {
	case errors.Is(err, billing.ErrNotConfigured):
		writeError(w, http.StatusConflict, s.billing.NotConfiguredError().Error())
	case errors.Is(err, billing.ErrBadCap), errors.Is(err, billing.ErrNoCustomer):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.As(err, &stripeErr):
		if stripeErr.Status >= 500 {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.fail(w, err)
	}
}

func (s *Server) handleBillingSetupIntent(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	secret, err := s.billing.SetupIntent(r.Context(), u.WorkspaceID)
	if err != nil {
		s.failBilling(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"clientSecret": secret})
}

func (s *Server) handleBillingPaymentMethod(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		PaymentMethodID string `json:"paymentMethodId"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.billing.Configured() {
		s.failBilling(w, billing.ErrNotConfigured)
		return
	}
	if b.PaymentMethodID == "" {
		writeError(w, http.StatusBadRequest, "paymentMethodId is required")
		return
	}
	pm, err := s.billing.AttachCard(r.Context(), u.WorkspaceID, b.PaymentMethodID)
	if err != nil {
		s.failBilling(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorID: u.ID, ActorEmail: u.Email, Action: "billing.card_added", Detail: map[string]any{"brand": pm.Brand, "last4": pm.Last4}})
	s.writeBilling(w, r, u.WorkspaceID)
}

func (s *Server) handleBillingCap(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		CapUSD *int `json:"capUSD"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.CapUSD == nil {
		writeError(w, http.StatusBadRequest, "capUSD is required")
		return
	}
	if err := s.billing.SetCap(r.Context(), u.WorkspaceID, *b.CapUSD); err != nil {
		s.failBilling(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorID: u.ID, ActorEmail: u.Email, Action: "billing.cap_changed", Detail: map[string]any{"capUSD": *b.CapUSD}})
	s.writeBilling(w, r, u.WorkspaceID)
}

// handleOperatorBilling is the exemption lever: an exempt workspace is
// never blocked by the gate.
func (s *Server) handleOperatorBilling(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	var b struct {
		Exempt *bool `json:"exempt"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.Exempt == nil {
		writeError(w, http.StatusBadRequest, "exempt is required")
		return
	}
	id := r.PathValue("id")
	if _, err := s.store.GetWorkspace(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.billing.SetExempt(r.Context(), id, *b.Exempt); err != nil {
		s.failBilling(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: id, ActorID: actor.ID, ActorEmail: actor.Email, Action: "billing.exempt", Detail: map[string]any{"exempt": *b.Exempt}})
	s.writeBilling(w, r, id)
}

func (s *Server) handleBillingResume(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.billing.Resume(r.Context(), u.WorkspaceID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorID: u.ID, ActorEmail: u.Email, Action: "billing.resume_requested"})
	s.writeBilling(w, r, u.WorkspaceID)
}
func (s *Server) handleBillingCancel(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.billing.Cancel(r.Context(), u.WorkspaceID); err != nil {
		s.failBilling(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{WorkspaceID: u.WorkspaceID, ActorID: u.ID, ActorEmail: u.Email, Action: "billing.cancelled"})
	s.writeBilling(w, r, u.WorkspaceID)
}
func (s *Server) handleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid webhook body")
		return
	}
	if err := billing.VerifyWebhook(raw, r.Header.Get("Stripe-Signature"), s.billing.WebhookSecret, time.Now()); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid webhook signature")
		return
	}
	if err := s.billing.HandleWebhook(r.Context(), raw, r.Header.Get("Stripe-Signature")); err != nil {
		s.log.Error("Stripe webhook", "err", err)
		writeError(w, http.StatusServiceUnavailable, "Webhook reconciliation will be retried")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
