package deploy

import (
	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/stacktemplate"
	"context"
	"errors"
	"testing"
	"time"
)

type generationFakeStore struct {
	*fakeStore
	claims   []domain.ResourceClaim
	released []string
}

func (f *generationFakeStore) ReserveResources(_ context.Context, _ string, _ domain.QuotaSnapshot, c []domain.ResourceClaim) error {
	f.claims = append(f.claims, c...)
	return nil
}
func (f *generationFakeStore) ResourceClaims(_ context.Context, id string) ([]domain.ResourceClaim, error) {
	var out []domain.ResourceClaim
	for _, c := range f.claims {
		if c.State != "released" && (id == "" || c.AppID == id) {
			out = append(out, c)
		}
	}
	return out, nil
}
func (f *generationFakeStore) SetResourceClaimState(_ context.Context, id, state, _ string) error {
	for i := range f.claims {
		if f.claims[i].ID == id {
			f.claims[i].State = state
		}
	}
	return nil
}
func (f *generationFakeStore) ReserveCandidatePriority(context.Context, string) (int, error) {
	return 49999, nil
}
func (f *generationFakeStore) ReleaseCandidatePriority(_ context.Context, id string) error {
	f.released = append(f.released, id)
	return nil
}

type generationStacks struct {
	*fakeStacks
	template  string
	deployErr error
}

func (f *generationStacks) Template(context.Context, string) (string, error) { return f.template, nil }
func (f *generationStacks) Deploy(_ context.Context, name, template, _ string, _ map[string]string) (bool, error) {
	f.deployed = append(f.deployed, name)
	f.template = template
	f.status = awsx.StackStatus{State: awsx.StackInProgress}
	return true, f.deployErr
}

func TestGenerationPublicationLostResponseRestoresPreviousRelease(t *testing.T) {
	h := newHarness(t)
	h.withEdge()
	ctx := context.Background()
	a := h.createApp(t, false)
	d := h.latest(t, a.ID)
	d.GenerationPlanned = true
	d.NewGeneration = true
	d.BuildStatus = domain.PhaseSucceeded
	d.RolloutStatus = domain.PhaseRunning
	a.ResourceGeneration = d.ID
	d.RolloutApp = &a
	gs := &generationFakeStore{fakeStore: h.store}
	h.svc.store = gs
	previous := `{"Resources":{"Anchor":{"Type":"AWS::SSM::Parameter","Properties":{"Value":"old"}}}}`
	stacks := &generationStacks{fakeStacks: h.stacks, template: previous, deployErr: errors.New("response lost")}
	h.svc.aws.Stacks = stacks
	stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	stacks.outputs = map[string]string{"TargetGroupArn": "arn:healthy", "TaskDefinitionArn": "arn:task", "TaskRoleArn": "arn:task-role", "ExecutionRoleArn": "arn:execution-role", "SecurityGroupId": "sg-candidate"}
	ready, err := h.svc.publishGeneration(ctx, a, &d)
	if err == nil || ready {
		t.Fatal("lost publication response not surfaced")
	}
	saved := h.latest(t, a.ID)
	if saved.PublicationPhase != "root" || saved.PreviousRootTemplate != previous {
		t.Fatal("recovery evidence must precede mutation")
	}
	if err := h.svc.fail(ctx, d, "publication failed"); err != nil {
		t.Fatal(err)
	}
	d = h.latest(t, a.ID)
	if d.FinishedAt != nil || d.PublicationPhase != "recovering" {
		t.Fatal("failed before restoring prior route")
	}
	stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	stacks.deployErr = nil
	if err := h.svc.recoverGeneration(ctx, a, d); err != nil {
		t.Fatal(err)
	}
	if !sameTemplate(stacks.template, previous) || h.latest(t, a.ID).FinishedAt != nil {
		t.Fatal("recovery must wait for CloudFormation completion")
	}
	stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	if err := h.svc.recoverGeneration(ctx, a, h.latest(t, a.ID)); err != nil {
		t.Fatal(err)
	}
	if h.latest(t, a.ID).FinishedAt == nil {
		t.Fatal("completed recovery not recorded")
	}
}

func TestGenerationCancellationRestoresDirectECSRevision(t *testing.T) {
	h := newHarness(t)
	_, _, _, _, ecs := h.withEdge()
	ctx := context.Background()
	a := h.createApp(t, false)
	d := h.latest(t, a.ID)
	d.GenerationPlanned = true
	d.RolloutApp = &a
	d.BuildStatus = domain.PhaseSucceeded
	d.RolloutStatus = domain.PhaseRunning
	d.RolloutDriver = "ecs"
	d.TaskDefinition = "new"
	d.PreviousTaskDefinition = "old"
	if err := h.svc.fail(ctx, d, "Cancelled"); err != nil {
		t.Fatal(err)
	}
	d = h.latest(t, a.ID)
	ecs.rollout = awsx.RolloutState{TaskDefinition: "new", Status: "in-progress"}
	if err := h.svc.recoverGeneration(ctx, a, d); err != nil {
		t.Fatal(err)
	}
	if len(ecs.updates) != 1 || ecs.updates[0] != "old" || h.latest(t, a.ID).FinishedAt != nil {
		t.Fatal("cancel did not restore and wait")
	}
	ecs.rollout = awsx.RolloutState{TaskDefinition: "old", Status: "completed"}
	if err := h.svc.recoverGeneration(ctx, a, d); err != nil {
		t.Fatal(err)
	}
	if h.latest(t, a.ID).FinishedAt == nil {
		t.Fatal("recovery never completed")
	}
}

func TestGenerationPlanFreezesTransitionWithoutTouchingLiveResources(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := h.createApp(t, false)
	d := h.latest(t, a.ID)
	h.svc.store = &generationFakeStore{fakeStore: h.store}
	a.Tier = domain.TierReliable
	planned, err := h.svc.planGeneration(ctx, a, &d)
	if err != nil {
		t.Fatal(err)
	}
	if !d.NewGeneration || planned.ResourceGeneration == "" || len(h.stacks.deployed) > 0 {
		t.Fatal("planning touched serving resources")
	}
	a.Tier = domain.TierStandard
	retried, err := h.svc.planGeneration(ctx, a, &d)
	if err != nil || retried.Tier != domain.TierReliable {
		t.Fatal("retry lost selected resource settings")
	}
	if h.svc.stackName(planned) == stacktemplate.StackName(h.svc.cfg.PlatformName, a.Slug) {
		t.Fatal("candidate shares legacy root identity")
	}
}

func TestStorageRemovalWaitsForAppliedReleaseAndRootUpdate(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	desired := h.createApp(t, false)
	st := &generationFakeStore{fakeStore: h.store}
	h.svc.store = st
	stacks := &generationStacks{fakeStacks: h.stacks, template: `{"Resources":{"Bucket":{"Type":"AWS::S3::Bucket"}}}`}
	h.svc.aws.Stacks = stacks
	stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	stacks.outputs = map[string]string{"TargetGroupArn": "target"}
	bucket := &fakeBuckets{exists: true, empty: false}
	h.svc.aws.Buckets = bucket
	applied := desired
	applied.ResourceGeneration = "live"
	applied.HasStorage = true
	applied.StorageRetentionDays = 30
	d := h.latest(t, desired.ID)
	finished := time.Now().Add(-time.Hour)
	d.GenerationPlanned = true
	d.RolloutApp = &applied
	d.BuildStatus = domain.PhaseSucceeded
	d.RolloutStatus = domain.PhaseSucceeded
	d.FinishedAt = &finished
	if err := h.store.UpdateDeployment(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.trimRoot(ctx, desired, d); err != nil {
		t.Fatal(err)
	}
	if len(bucket.deleted) != 0 {
		t.Fatal("desired removal deleted storage still used by the applied release")
	}
	applied.HasStorage = false
	stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	if _, err := h.svc.trimRoot(ctx, desired, d); err != nil {
		t.Fatal(err)
	}
	if len(bucket.deleted) != 0 {
		t.Fatal("bucket deleted before CloudFormation released ownership")
	}
	stacks.status = awsx.StackStatus{State: awsx.StackComplete}
	if _, err := h.svc.trimRoot(ctx, desired, d); err != nil {
		t.Fatal(err)
	}
	if len(bucket.deleted) != 1 {
		t.Fatal("confirmed storage removal was stranded")
	}
}

func TestRuntimeChangeReservesANewGenerationEvenWithMatchingShape(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	app := h.createApp(t, false)
	old := h.latest(t, app.ID)
	prior := app
	prior.Runtime = domain.RuntimeStatic
	prior.ResourceGeneration = "old-static"
	old.RolloutApp = &prior
	old.BuildStatus = domain.PhaseSucceeded
	old.RolloutStatus = domain.PhaseSucceeded
	now := time.Now()
	old.FinishedAt = &now
	if err := h.store.UpdateDeployment(ctx, old); err != nil {
		t.Fatal(err)
	}
	st := &generationFakeStore{fakeStore: h.store}
	h.svc.store = st
	next := domain.Deployment{AppID: app.ID, BuildStatus: domain.PhaseSucceeded, RolloutStatus: domain.PhasePending}
	if err := h.store.CreateDeployment(ctx, &next); err != nil {
		t.Fatal(err)
	}
	spec, err := h.svc.generationSpec(ctx, app, next)
	if err != nil {
		t.Fatal(err)
	}
	app.ShapeHash = stacktemplate.ShapeHash(spec)
	planned, err := h.svc.planGeneration(ctx, app, &next)
	if err != nil {
		t.Fatal(err)
	}
	if !next.NewGeneration || planned.ResourceGeneration == prior.ResourceGeneration {
		t.Fatal("runtime change bypassed compute admission because rendered shapes matched")
	}
}
