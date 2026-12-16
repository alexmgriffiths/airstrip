package billing

import (
	"context"
	"fmt"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/telemetry"
)

// Reasons a workspace is blocked.
const (
	ReasonNoCard = "no_card"
	ReasonCapped = "capped"
)

// Decision is the gate's answer for one workspace.
type Decision struct {
	Blocked bool
	Reason  string // no_card | capped; "" when not blocked
	Message string // what to tell the person, in plain words
}

// Hook is the shape other packages take the gate as, so they never import
// billing: blocked, the reason, the message. Gate.Hook returns the bare
// function type so it assigns to any package's own alias (deploy.GateHook).
type Hook = func(ctx context.Context, workspaceID string) (blocked bool, reason, msg string)

// Gate decides whether a workspace may create or deploy apps right now.
// The enforcement controller separately suspends ongoing workloads.
type Gate struct {
	svc *Service
}

func NewGate(svc *Service) *Gate { return &Gate{svc: svc} }

// Check reads the workspace's card, cap and month-to-date and decides.
// Not configured and exempt workspaces are never blocked.
func (g *Gate) Check(ctx context.Context, workspaceID string) (Decision, error) {
	if g == nil || g.svc == nil || !g.svc.Configured() {
		return Decision{}, nil
	}
	b, err := g.svc.Store.GetWorkspaceBilling(ctx, workspaceID)
	if err != nil {
		return Decision{}, err
	}
	if b.Exempt {
		return Decision{}, nil
	}
	mtd, err := g.svc.RawUsage(ctx, workspaceID)
	if err != nil {
		return Decision{}, err
	}
	if b.SuspendedReason != "" {
		return Decision{Blocked: true, Reason: b.SuspendedReason, Message: "This workspace is paused. Resolve its billing restriction and resume it in Workspace › Billing."}, nil
	}
	if invoices, ok := g.svc.Store.(InvoiceStore); ok {
		debt, err := invoices.HasPaymentDebt(ctx, workspaceID)
		if err != nil {
			return Decision{}, err
		}
		if debt {
			return Decision{Blocked: true, Reason: "payment_failed", Message: "A workspace invoice needs payment. Update the card in Workspace › Billing."}, nil
		}
	}
	if d := g.svc.spendingDecision(b, mtd); d.Blocked {
		return d, nil
	}
	return g.svc.allowanceDecision(ctx, workspaceID)
}

// Hook adapts Check to the function shape deploy (and anything else that
// gates on billing) takes. Failed reads block admissions until a retry succeeds.
func (g *Gate) Hook() Hook {
	return func(ctx context.Context, workspaceID string) (bool, string, string) {
		d, err := g.Check(ctx, workspaceID)
		if err != nil {
			if g != nil && g.svc != nil && g.svc.Log != nil {
				g.svc.Log.Error("billing gate", "workspace", workspaceID, "err", err)
			}
			return true, "billing_unavailable", "Billing could not be checked. Try again shortly."
		}
		if d.Blocked {
			telemetry.CountBillingBlocked(ctx, d.Reason)
		}
		return d.Blocked, d.Reason, d.Message
	}
}

// decide is the pure decision table, shared with Status.
func decide(configured bool, b domain.WorkspaceBilling, monthToDate float64) Decision {
	if !configured || b.Exempt {
		return Decision{}
	}
	if b.StripeCustomerID == "" || b.PaymentMethod == nil {
		return Decision{Blocked: true, Reason: ReasonNoCard, Message: "Add a payment card in Workspace › Billing before creating or deploying apps."}
	}
	if monthToDate >= float64(b.CapUSD) {
		return Decision{Blocked: true, Reason: ReasonCapped, Message: fmt.Sprintf("This workspace reached its monthly spending cap of $%d. Raise the cap in Workspace › Billing to deploy again.", b.CapUSD)}
	}
	return Decision{}
}
