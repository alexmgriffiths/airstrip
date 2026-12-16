package deploy

import (
	"context"
	"errors"
	"testing"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
)

// blockingGate is a gate that blocks every workspace with one reason.
func blockingGate(reason, msg string) GateHook {
	return func(context.Context, string) (bool, string, string) { return true, reason, msg }
}

func TestBillingGateBlocksCreateAndDeploy(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// No gate: everything passes (the default for every other test).
	app := h.createApp(t, false)

	h.svc.Gate = blockingGate("no_card", "Add a payment card in Workspace › Billing before creating or deploying apps.")
	_, err := h.svc.CreateApp(ctx, adminActor, CreateAppInput{Name: "second", RepoID: 7, Builder: domain.BuilderBuildpacks})
	var blocked *BillingBlocked
	if !errors.As(err, &blocked) || blocked.Reason != "no_card" || blocked.Message == "" || err.Error() != blocked.Message {
		t.Fatalf("create while blocked: %v", err)
	}
	if _, err := h.svc.DeployHead(ctx, adminActor, app); !errors.As(err, &blocked) || blocked.Reason != "no_card" {
		t.Fatalf("deploy while blocked: %v", err)
	}
	// Settings that only touch the record still work, as does the gate
	// letting everything through again.
	h.svc.Gate = func(context.Context, string) (bool, string, string) { return false, "", "" }
	if _, err := h.svc.CreateApp(ctx, adminActor, CreateAppInput{Name: "second", RepoID: 7, Builder: domain.BuilderBuildpacks}); err != nil {
		t.Fatalf("create with an open gate: %v", err)
	}
}

func TestBillingGateRecordsBlockedPush(t *testing.T) {
	h := newHarness(t)
	app := h.createApp(t, false)
	ctx := context.Background()
	// Finish the first deployment so the app is idle and live.
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)
	before := h.latest(t, app.ID)

	h.svc.Gate = blockingGate("capped", "This workspace reached its monthly spending cap of $25. Raise the cap in Workspace › Billing to deploy again.")
	h.svc.HandlePush(pushEvent("bbb222", "over the cap"))
	d := h.latest(t, app.ID)
	if d.Number != before.Number+1 || d.Trigger != domain.TriggerPush || d.CommitSHA != "bbb222" || d.TriggeredBy != "github" {
		t.Fatalf("blocked push must be recorded as a new deployment: %+v", d)
	}
	if d.Status() != domain.StatusFailed || d.BuildStatus != domain.PhaseFailed || d.RolloutStatus != domain.PhaseSkipped || d.FinishedAt == nil || d.StackEvent != "This workspace reached its monthly spending cap of $25. Raise the cap in Workspace › Billing to deploy again." {
		t.Fatalf("blocked push must be a finished failure carrying the gate's message: %+v", d)
	}
	if busy, _ := h.store.HasInProgress(ctx, app.ID); busy {
		t.Fatal("nothing must be in progress after a blocked push")
	}
	// The live deployment is untouched: the app keeps running.
	if live, err := h.store.LiveDeployment(ctx, app.ID); err != nil || live.ID != before.ID {
		t.Fatalf("live deployment changed: %+v %v", live, err)
	}
	if !hasAction(h.auditActions(), "deploy.push_blocked") {
		t.Fatal("a blocked push must be audited")
	}
}
