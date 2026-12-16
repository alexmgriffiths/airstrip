package deploy

import (
	"context"
	"errors"
	"time"

	"airstrip/api/internal/domain"
)

// GateHook is the billing gate as deploy sees it (internal/billing supplies
// it; kept as a function so deploy never imports billing): whether the
// workspace is blocked from creating or deploying apps, the reason
// (no_card | capped) and the message to show.
type GateHook func(ctx context.Context, workspaceID string) (blocked bool, reason, msg string)

// BillingBlocked is the error a gated action returns; the API maps it to
// 402 with the reason and the message.
type BillingBlocked struct {
	Reason  string
	Message string
}

func (e *BillingBlocked) Error() string { return e.Message }

// billingCheck asks the gate, when there is one.
func (s *Service) billingCheck(ctx context.Context, workspaceID string) error {
	if s.Gate == nil {
		return nil
	}
	blocked, reason, msg := s.Gate(ctx, workspaceID)
	if !blocked {
		return nil
	}
	return &BillingBlocked{Reason: reason, Message: msg}
}

// pushBlocked is the gate on the push path. A blocked push is recorded as
// a failed deployment carrying the gate's message, so the person who
// pushed sees why nothing happened; the app keeps running as it was.
func (s *Service) pushBlocked(ctx context.Context, app domain.App, sha, message string) bool {
	err := s.billingCheck(ctx, app.WorkspaceID)
	if err == nil {
		return false
	}
	now := time.Now()
	d := domain.Deployment{
		AppID:         app.ID,
		CommitSHA:     sha,
		CommitMessage: message,
		Trigger:       domain.TriggerPush,
		TriggeredBy:   "github",
		BuildStatus:   domain.PhaseFailed,
		RolloutStatus: domain.PhaseSkipped,
		StackEvent:    err.Error(),
	}
	if cerr := s.store.CreateDeployment(ctx, &d); cerr != nil {
		s.log.Error("record blocked push", "app", app.Name, "err", cerr)
		return true
	}
	d.FinishedAt = &now
	if uerr := s.store.UpdateDeployment(ctx, d); uerr != nil {
		s.log.Error("finish blocked push", "app", app.Name, "err", uerr)
	}
	reason := ""
	var blocked *BillingBlocked
	if errors.As(err, &blocked) {
		reason = blocked.Reason
	}
	s.log.Warn("push blocked by billing", "app", app.Name, "sha", sha, "reason", reason)
	s.audit(ctx, domain.User{}, "deploy.push_blocked", &app, map[string]any{"number": d.Number, "sha": sha, "reason": reason})
	return true
}
