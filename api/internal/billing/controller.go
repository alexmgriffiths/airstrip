package billing

import (
	"context"
	"errors"
	"time"

	"airstrip/api/internal/domain"
)

type EnforcementStore interface {
	BillingWorkspaces(context.Context) ([]domain.WorkspaceBilling, error)
	SetBillingSuspension(context.Context, string, string) error
	RequestBillingResume(context.Context, string) error
	CancelBilling(context.Context, string) error
}

// Restrictions are persisted before cloud calls. Failed enforcement is retried;
// it never clears the suspension or resumes a workload on a read failure.
func (s *Service) Enforce(ctx context.Context) error {
	if !s.Configured() {
		return nil
	}
	st, ok := s.Store.(EnforcementStore)
	if !ok {
		return errors.New("billing enforcement persistence unavailable")
	}
	workspaces, err := st.BillingWorkspaces(ctx)
	if err != nil {
		return err
	}
	var failures []error

	for _, workspace := range workspaces {
		err := s.withWorkspaceLock(ctx, workspace.WorkspaceID, func(ctx context.Context) error {
			b, err := s.Store.GetWorkspaceBilling(ctx, workspace.WorkspaceID)
			if err != nil {
				return err
			}
			reason, err := s.eligibility(ctx, b)
			if err != nil {
				return err
			}

			if reason != "" && b.SuspendedReason == "" {
				if apps, ok := s.Store.(interface {
					CountApps(context.Context, string) (int, error)
				}); ok {
					count, err := apps.CountApps(ctx, b.WorkspaceID)
					if err != nil {
						return err
					}
					if count == 0 {
						return nil
					}
				}
			}
			if reason != "" {
				if err := st.SetBillingSuspension(ctx, b.WorkspaceID, reason); err != nil {
					return err
				}
			} else if b.SuspendedReason != "" && !b.ResumeRequested && !b.Exempt {
				reason = b.SuspendedReason
			}
			if s.ControlWorkloads != nil {
				if err := s.ControlWorkloads(ctx, b.WorkspaceID, reason != ""); err != nil {
					return err
				}
			}
			if reason == "" && b.SuspendedReason != "" {
				return st.SetBillingSuspension(ctx, b.WorkspaceID, "")
			}
			return nil
		})
		if err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}
func (s *Service) eligibility(ctx context.Context, b domain.WorkspaceBilling) (string, error) {
	if b.Exempt {
		return "", nil
	}
	if b.CancelledAt != nil {
		return "cancelled", nil
	}
	if invoices, ok := s.Store.(InvoiceStore); ok {
		debt, err := invoices.HasPaymentDebt(ctx, b.WorkspaceID)
		if err != nil {
			return "", err
		}
		if debt {
			return "payment_failed", nil
		}
	}
	total, err := s.RawUsage(ctx, b.WorkspaceID)
	if err != nil {
		return "", err
	}
	if decision := s.spendingDecision(b, total); decision.Blocked {
		return decision.Reason, nil
	}
	decision, err := s.allowanceDecision(ctx, b.WorkspaceID)
	return decision.Reason, err
}
func (s *Service) Resume(ctx context.Context, ws string) error {
	return s.withWorkspaceLock(ctx, ws, func(ctx context.Context) error { return s.resumeOwned(ctx, ws) })
}
func (s *Service) resumeOwned(ctx context.Context, ws string) error {
	st, ok := s.Store.(EnforcementStore)
	if !ok {
		return errors.New("billing enforcement persistence unavailable")
	}
	b, err := s.Store.GetWorkspaceBilling(ctx, ws)
	if err != nil {
		return err
	}
	b.CancelledAt = nil // explicit resume also reactivates a cancelled workspace
	reason, err := s.eligibility(ctx, b)
	if err != nil {
		return err
	}
	if reason != "" {
		return errors.New("resolve the workspace's payment or spending restriction before resuming")
	}
	return st.RequestBillingResume(ctx, ws)
}
func (s *Service) Cancel(ctx context.Context, ws string) error {
	st, ok := s.Store.(EnforcementStore)
	if !ok {
		return errors.New("billing enforcement persistence unavailable")
	}
	return s.withWorkspaceLock(ctx, ws, func(ctx context.Context) error { return st.CancelBilling(ctx, ws) })
}
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {

		if meter, ok := s.Store.(interface {
			MeterResources(context.Context, time.Time) error
		}); ok {
			if err := meter.MeterResources(ctx, s.now()); err != nil && s.Log != nil {
				s.Log.Error("meter usage", "err", err)
			}
		}
		if err := s.Enforce(ctx); err != nil && s.Log != nil {
			s.Log.Error("billing enforcement", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) withWorkspaceLock(ctx context.Context, ws string, fn func(context.Context) error) error {
	if lock, ok := s.Store.(interface {
		WithWorkerLock(context.Context, string, func(context.Context) error) error
	}); ok {
		return lock.WithWorkerLock(ctx, "billing/"+ws, fn)
	}
	return fn(ctx)
}
func (s *Service) RunCollection(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		if err := s.Collect(ctx); err != nil && s.Log != nil {
			s.Log.Error("invoice collection", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
