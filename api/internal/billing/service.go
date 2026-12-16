package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
)

// Store is the persistence the billing service depends on. *store.Store
// satisfies it; tests use fakes.
type Store interface {
	GetWorkspace(ctx context.Context, id string) (domain.Workspace, error)
	GetWorkspaceBilling(ctx context.Context, workspaceID string) (domain.WorkspaceBilling, error)
	SetStripeCustomer(ctx context.Context, workspaceID, customerID string) error
	SetPaymentMethod(ctx context.Context, workspaceID string, pm domain.PaymentMethod) error
	SetBillingCap(ctx context.Context, workspaceID string, capUSD int) error
	SetBillingExempt(ctx context.Context, workspaceID string, exempt bool) error
	UsageStore
}

// Cap bounds: a cap below the minimum could never be met, and the top is
// a sanity check against a typo.
const (
	MinCapUSD = 5
	MaxCapUSD = 10000
)

var (
	// ErrNotConfigured: no Stripe keys on this deployment; the gate is off.
	ErrNotConfigured = errors.New("billing is not set up on this deployment")
	ErrBadCap        = fmt.Errorf("the monthly cap must be between $%d and $%d", MinCapUSD, MaxCapUSD)
	ErrNoCustomer    = errors.New("add a card first: start with a setup intent")
)

// Service is billing as the handlers and the gate see it.
type Service struct {
	ControlWorkloads  func(context.Context, string, bool) error
	CollectionEnabled bool
	CollectionStart   time.Time
	WebhookSecret     string
	Stripe            *Stripe // nil when billing is not configured
	Store             Store
	Rates             Rates
	MinimumUSD        float64
	PublishableKey    string
	ProductName       string
	Log               *slog.Logger
	Now               func() time.Time // nil means time.Now
}

// New builds the service from configuration. Without both Stripe keys the
// service reports configured: false and the gate never blocks.
func New(cfg config.Config, st Store, log *slog.Logger) *Service {
	s := &Service{
		CollectionEnabled: cfg.BillingCollectionEnabled, WebhookSecret: cfg.StripeWebhookSecret,
		Store:          st,
		Rates:          RatesFromConfig(cfg),
		MinimumUSD:     float64(cfg.BillingMinimumUSD),
		PublishableKey: cfg.StripePublishableKey,
		ProductName:    cfg.ProductName,
		Log:            log,
	}
	s.CollectionStart, _ = time.Parse("2006-01-02", cfg.BillingCollectionStart)
	if cfg.BillingConfigured() {
		s.Stripe = NewStripe(cfg.StripeSecretKey)
	}
	return s
}

// Configured reports whether Stripe is wired in, which is what turns the gate on.
func (s *Service) Configured() bool { return s.Stripe != nil }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NotConfiguredError is the message the POST/PUT routes answer with.
func (s *Service) NotConfiguredError() error {
	return fmt.Errorf("billing is not set up for this %s deployment", s.ProductName)
}

// Status is the Billing page.
type Status struct {
	AllowOverages     bool
	UsageUSD          float64
	Freshness         []domain.UsageFreshness
	Allowances        map[string]float64
	SuspendedReason   string
	CollectionEnabled bool
	Usage             []domain.UsageLine
	Invoices          []domain.Invoice
	Configured        bool
	Status            string // ok | no_card | capped | exempt
	PaymentMethod     *domain.PaymentMethod
	CapUSD            int
	MinimumUSD        float64
	MonthToDateUSD    float64
	PublishableKey    string
}

// MonthToDate is the workspace's spend this month, minimum applied.
func (s *Service) MonthToDate(ctx context.Context, workspaceID string) (float64, error) {
	total, err := MonthToDate(ctx, s.Store, s.Rates, s.MinimumUSD, workspaceID, s.now())
	if err != nil {
		return 0, err
	}
	if ledger, ok := s.Store.(interface {
		AuthorizedUsageTotal(context.Context, string, time.Time, time.Time) (float64, error)
	}); ok {
		from, to := MonthBounds(s.now())
		authorized, err := ledger.AuthorizedUsageTotal(ctx, workspaceID, from, to)
		if err != nil {
			return 0, err
		}
		return min(total, max(authorized, s.MinimumUSD)), nil
	}
	return total, nil
}

func (s *Service) RawUsage(ctx context.Context, ws string) (float64, error) {
	if ledger, ok := s.Store.(interface {
		LedgerTotal(context.Context, string, time.Time, time.Time) (float64, error)
	}); ok {
		from, to := MonthBounds(s.now())
		return ledger.LedgerTotal(ctx, ws, from, to)
	}
	return MonthToDate(ctx, s.Store, s.Rates, 0, ws, s.now())
}
func (s *Service) spendingDecision(b domain.WorkspaceBilling, usage float64) Decision {
	if !b.AllowOverages && s.MinimumUSD > 0 {
		b.CapUSD = int(s.MinimumUSD)
	}
	d := decide(s.Configured(), b, usage)
	if d.Reason == ReasonCapped && !b.AllowOverages {
		d.Message = fmt.Sprintf("This workspace used its $%.0f included credit. Enable overages or wait until the next billing month, then resume.", s.MinimumUSD)
	}
	return d
}
func (s *Service) SetOverages(ctx context.Context, ws string, enabled bool) error {
	st, ok := s.Store.(interface {
		SetBillingOverages(context.Context, string, bool) error
	})
	if !ok {
		return errors.New("billing preference persistence unavailable")
	}
	return s.withWorkspaceLock(ctx, ws, func(ctx context.Context) error {
		if enabled {
			b, err := s.Store.GetWorkspaceBilling(ctx, ws)
			if err != nil {
				return err
			}
			if float64(b.CapUSD) < s.MinimumUSD {
				return fmt.Errorf("%w; set a cap of at least $%.0f before enabling overages", ErrBadCap, s.MinimumUSD)
			}
		}
		return st.SetBillingOverages(ctx, ws, enabled)
	})
}

// Status reads the workspace's card, cap and month-to-date. Not configured
// reads as status ok with nothing else filled in.
func (s *Service) Status(ctx context.Context, workspaceID string) (Status, error) {
	b, err := s.Store.GetWorkspaceBilling(ctx, workspaceID)
	if err != nil {
		return Status{}, err
	}
	out := Status{Configured: s.Configured(), Status: "ok", PaymentMethod: b.PaymentMethod, CapUSD: b.CapUSD, MinimumUSD: s.MinimumUSD, PublishableKey: s.PublishableKey}
	mtd, err := s.MonthToDate(ctx, workspaceID)
	if err != nil {
		return Status{}, err
	}
	out.MonthToDateUSD = mtd
	out.AllowOverages = b.AllowOverages
	out.Allowances = IncludedAllowances
	out.UsageUSD, err = s.RawUsage(ctx, workspaceID)
	if err != nil {
		return Status{}, err
	}
	if freshness, ok := s.Store.(interface {
		UsageFreshness(context.Context, string) ([]domain.UsageFreshness, error)
	}); ok {
		out.Freshness, err = freshness.UsageFreshness(ctx, workspaceID)
		if err != nil {
			return Status{}, err
		}
	}
	out.SuspendedReason, out.CollectionEnabled = b.SuspendedReason, s.CollectionEnabled
	if ledger, ok := s.Store.(interface {
		UsageLines(context.Context, string, time.Time, time.Time) ([]domain.UsageLine, error)
	}); ok {
		from, to := MonthBounds(s.now())
		out.Usage, err = ledger.UsageLines(ctx, workspaceID, from, to)
		if err != nil {
			return Status{}, err
		}
	}
	if invoices, ok := s.Store.(InvoiceStore); ok {
		out.Invoices, err = invoices.ListInvoices(ctx, workspaceID)
		if err != nil {
			return Status{}, err
		}
	}
	if !s.Configured() {
		return out, nil
	}
	d, err := NewGate(s).Check(ctx, workspaceID)
	if err != nil {
		return Status{}, err
	}
	switch {
	case b.Exempt:
		out.Status = "exempt"
	case d.Blocked:
		out.Status = d.Reason
	}
	return out, nil
}

// SetupIntent makes sure the workspace has a Stripe customer, then starts
// collecting a card. Returns the client secret for Stripe.js.
func (s *Service) SetupIntent(ctx context.Context, workspaceID string) (string, error) {
	if !s.Configured() {
		return "", ErrNotConfigured
	}
	customer, err := s.ensureCustomer(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	return s.Stripe.CreateSetupIntent(ctx, customer, randomKey("ws-"+workspaceID+"-setup"))
}

func (s *Service) ensureCustomer(ctx context.Context, workspaceID string) (string, error) {
	b, err := s.Store.GetWorkspaceBilling(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	if b.StripeCustomerID != "" {
		return b.StripeCustomerID, nil
	}
	ws, err := s.Store.GetWorkspace(ctx, workspaceID)
	if err != nil {
		return "", err
	}
	id, err := s.Stripe.CreateCustomer(ctx, ws.Name, workspaceID, "ws-"+workspaceID+"-customer")
	if err != nil {
		return "", err
	}
	if err := s.Store.SetStripeCustomer(ctx, workspaceID, id); err != nil {
		return "", err
	}
	return id, nil
}

// AttachCard takes the payment method Stripe.js confirmed, attaches it to
// the customer as the default, and stores what the Billing page shows.
func (s *Service) AttachCard(ctx context.Context, workspaceID, paymentMethodID string) (domain.PaymentMethod, error) {
	if !s.Configured() {
		return domain.PaymentMethod{}, ErrNotConfigured
	}
	if paymentMethodID == "" {
		return domain.PaymentMethod{}, errors.New("paymentMethodId is required")
	}
	b, err := s.Store.GetWorkspaceBilling(ctx, workspaceID)
	if err != nil {
		return domain.PaymentMethod{}, err
	}
	if b.StripeCustomerID == "" {
		return domain.PaymentMethod{}, ErrNoCustomer
	}
	if err := s.Stripe.AttachPaymentMethod(ctx, paymentMethodID, b.StripeCustomerID, "ws-"+workspaceID+"-attach-"+paymentMethodID); err != nil {
		return domain.PaymentMethod{}, err
	}
	if err := s.Stripe.SetDefaultPaymentMethod(ctx, b.StripeCustomerID, paymentMethodID, "ws-"+workspaceID+"-default-"+paymentMethodID); err != nil {
		return domain.PaymentMethod{}, err
	}
	pm, err := s.Stripe.GetPaymentMethod(ctx, paymentMethodID)
	if err != nil {
		return domain.PaymentMethod{}, err
	}
	stored := domain.PaymentMethod{ID: pm.ID, Brand: pm.Brand, Last4: pm.Last4, ExpMonth: pm.ExpMonth, ExpYear: pm.ExpYear}
	if err := s.Store.SetPaymentMethod(ctx, workspaceID, stored); err != nil {
		return domain.PaymentMethod{}, err
	}
	return stored, nil
}

// SetCap changes the monthly spending cap. Works without Stripe, so a
// deployment can set expectations before billing is switched on.
func (s *Service) SetCap(ctx context.Context, workspaceID string, capUSD int) error {
	if capUSD < MinCapUSD || capUSD > MaxCapUSD {
		return ErrBadCap
	}
	if float64(capUSD) < s.MinimumUSD {
		return fmt.Errorf("%w; this workspace's minimum is $%.0f", ErrBadCap, s.MinimumUSD)
	}
	return s.withWorkspaceLock(ctx, workspaceID, func(ctx context.Context) error { return s.Store.SetBillingCap(ctx, workspaceID, capUSD) })
}

// SetExempt is the operator's lever: an exempt workspace is never blocked.
func (s *Service) SetExempt(ctx context.Context, workspaceID string, exempt bool) error {
	return s.withWorkspaceLock(ctx, workspaceID, func(ctx context.Context) error { return s.Store.SetBillingExempt(ctx, workspaceID, exempt) })
}
