package deploy

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
)

func TestBuildIdentityIncludesRuntimeSettingsAndVariables(t *testing.T) {
	h := newHarness(t)
	h.withEdge()
	ctx := context.Background()
	a := h.createRuntimeApp(t, domain.RuntimeStatic, "vite", domain.BuilderStatic)
	key, err := h.svc.buildKey(ctx, a, "samecommit")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*domain.App){func(a *domain.App) { a.Runtime = domain.RuntimeServerless }, func(a *domain.App) { a.BuildCommand = "npm run other" }, func(a *domain.App) { a.OutputDir = "other" }} {
		b := a
		change(&b)
		other, err := h.svc.buildKey(ctx, b, "samecommit")
		if err != nil || other == key {
			t.Fatalf("build config reused: %s %v", other, err)
		}
	}
	if err := h.svc.SetEnv(ctx, actor, a, map[string]string{"VITE_API_URL": "https://api.example"}); err != nil {
		t.Fatal(err)
	}
	other, err := h.svc.buildKey(ctx, a, "samecommit")
	if err != nil || other == key {
		t.Fatalf("variable revision not included: %s %v", other, err)
	}
	h.svc.tick(ctx)
	env := h.build.started[0]
	param := env["BUILD_VAR_VITE_API_URL"]
	if param == "" || h.ssm.params[param] != "https://api.example" {
		t.Fatalf("build variable not staged: %v", env)
	}
	for _, v := range env {
		if v == "https://api.example" {
			t.Fatal("plaintext secret passed to CodeBuild StartBuild")
		}
	}
}

func TestECSRollbackAndCancellationIdentity(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "rollback", true: "cancel"}[cancel], func(t *testing.T) {
			h := newHarness(t)
			_, _, _, _, ecs := h.withEdge()
			ctx := context.Background()
			a := h.createApp(t, false)
			d := h.latest(t, a.ID)
			d.BuildStatus, d.RolloutStatus = domain.PhaseSucceeded, domain.PhaseRunning
			d.TaskDefinition, d.PreviousTaskDefinition, d.RolloutDriver = "new", "old", "ecs"
			d.RolloutStartedAt = time.Now().Add(-time.Minute)
			if err := h.store.UpdateDeployment(ctx, d); err != nil {
				t.Fatal(err)
			}
			if cancel {
				ecs.rollout = awsx.RolloutState{Status: "in-progress", TaskDefinition: "new"}
				if err := h.svc.cancelOwned(ctx, a, d, "Cancelled", "deploy.cancel", actor); err != nil {
					t.Fatal(err)
				}
				d = h.latest(t, a.ID)
				if !d.InProgress() || d.RolloutDriver != "ecs-cancel" || len(ecs.updates) != 1 || ecs.updates[0] != "old" {
					t.Fatalf("cancel did not wait for restoration: %+v %v", d, ecs.updates)
				}
			}
			ecs.rollout = awsx.RolloutState{Status: "completed", TaskDefinition: "old"}
			if err := h.svc.pollService(ctx, a, d); err != nil {
				t.Fatal(err)
			}
			if got := h.latest(t, a.ID); got.Status() != domain.StatusFailed {
				t.Fatalf("old PRIMARY was declared live: %+v", got)
			}
		})
	}
}

func TestFailedServerlessPreparationDoesNotPublish(t *testing.T) {
	h := newHarness(t)
	_, kv, _, fns, _ := h.withEdge()
	ctx := context.Background()
	a := h.createRuntimeApp(t, domain.RuntimeServerless, "next", domain.BuilderBuildpacks)
	d := h.latest(t, a.ID)
	host := h.svc.hostname(a)
	kv.keys[host] = `{"a":"old-build","s":"old-server","k":"old-key"}`
	previous := kv.keys[host]
	d.Artifact = a.Slug + "/new-build"
	d.BuildStatus = domain.PhaseSucceeded
	fns.releaseError = errors.New("health check returned 500")
	if err := h.svc.finishServerless(ctx, a, d, true); err != nil {
		t.Fatal(err)
	}
	if kv.keys[host] != previous {
		t.Fatal("failed preparation changed the live edge pointer")
	}
	if got := h.latest(t, a.ID); got.Status() != domain.StatusFailed || !strings.Contains(got.StackEvent, "health check") {
		t.Fatalf("failure not recorded: %+v", got)
	}
}

func TestSettingsSavedDuringRolloutAreReconciled(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := h.createApp(t, false)
	h.svc.tick(ctx)
	h.build.result = awsx.BuildResult{Status: awsx.BuildSucceeded}
	h.images.digest = "sha256:one"
	h.svc.tick(ctx)
	h.svc.tick(ctx)
	d := h.latest(t, a.ID)
	if d.RolloutStatus != domain.PhaseRunning {
		t.Fatalf("not rolling: %+v", d)
	}
	if err := h.svc.SetEnv(ctx, actor, a, map[string]string{"NEXT_PUBLIC_URL": "https://new.example"}); err != nil {
		t.Fatal(err)
	}
	if h.latest(t, a.ID).Number != d.Number {
		t.Fatal("must defer admission until rollout finishes")
	}
	h.stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	h.svc.tick(ctx)
	next := h.latest(t, a.ID)
	if next.Number != d.Number+1 || next.BuildStatus != domain.PhasePending {
		t.Fatalf("saved setting was dropped: %+v", next)
	}
}

func TestRuntimeConfigurationSnapshotSurvivesLaterEdits(t *testing.T) {
	h := newHarness(t)
	h.withEdge()
	ctx := context.Background()
	a := h.createRuntimeApp(t, domain.RuntimeServerless, "next", domain.BuilderBuildpacks)
	if err := h.svc.SetEnv(ctx, actor, a, map[string]string{"API_KEY": "old"}); err != nil {
		t.Fatal(err)
	}
	d := h.latest(t, a.ID)
	// An interrupted attempt left a parameter that is no longer in metadata.
	prefix := h.svc.paramPrefix(a) + "/releases/" + d.ID
	h.ssm.params[prefix+"/REMOVED"] = "stale"
	if err := h.svc.snapshotRuntimeConfig(ctx, a, &d); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.ssm.params[prefix+"/REMOVED"]; ok {
		t.Fatal("partial snapshot retained a removed key")
	}
	h.ssm.params[h.svc.paramPrefix(a)+"/API_KEY"] = "new"
	if err := h.svc.snapshotRuntimeConfig(ctx, a, &d); err != nil {
		t.Fatal(err)
	}
	if h.ssm.params[d.RuntimeConfigPrefix+"/API_KEY"] != "old" {
		t.Fatal("retry modified an immutable snapshot")
	}
	if d.RuntimeEnvHash == "" || d.RuntimeConfigPrefix == h.svc.paramPrefix(a) {
		t.Fatal("snapshot identity is missing")
	}
}
