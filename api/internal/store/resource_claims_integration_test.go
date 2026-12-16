package store

import (
	"airstrip/api/internal/domain"
	"context"
	"sync"
	"testing"
	"time"
)

func TestIntegrationRegionalReservationsSerializeAndSurviveDeletion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	sample := domain.QuotaSnapshot{ObservedAt: time.Now(), Limits: map[string]int64{"stacks": 2}, Used: map[string]int64{"stacks": 1}}
	claim := func(id string) domain.ResourceClaim {
		return domain.ResourceClaim{ID: id, AppID: "deleted-app", WorkspaceID: "deleted-workspace", DeploymentID: id, Region: "us-east-1", Kind: "compute", Name: id, Units: map[string]int64{"stacks": 1}}
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, id := range []string{"one", "two"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			results <- s.ReserveResources(ctx, "us-east-1", sample, []domain.ResourceClaim{claim(id)})
		}(id)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("concurrent admissions=%d, want one", success)
	}
	claims, err := s.ResourceClaims(ctx, "")
	if err != nil || len(claims) != 1 {
		t.Fatalf("claims %v %v", claims, err)
	}
	c := claims[0]
	sample.Used["stacks"] = 2 // provider now sees the admitted creation
	if err := s.ReserveResources(ctx, c.Region, sample, []domain.ResourceClaim{c}); err != nil {
		t.Fatalf("replay: %v", err)
	}
	changed := c
	changed.Name = "other"
	if s.ReserveResources(ctx, c.Region, sample, []domain.ResourceClaim{changed}) == nil {
		t.Fatal("identity rewrite accepted")
	}
	if s.SetResourceClaimState(ctx, c.ID, "released", "") == nil {
		t.Fatal("released before deletion verification")
	}
	if err := s.SetResourceClaimState(ctx, c.ID, "deleting", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetResourceClaimState(ctx, c.ID, "released", ""); err != nil {
		t.Fatal(err)
	}
	sample.ObservedAt = time.Now().Add(-3 * time.Minute)
	if s.ReserveResources(ctx, c.Region, sample, []domain.ResourceClaim{claim("stale")}) == nil {
		t.Fatal("stale observation admitted")
	}
	sample.ObservedAt = time.Now()
	sample.Used["stacks"] = 1
	if s.ReserveResources(ctx, c.Region, sample, []domain.ResourceClaim{claim("batch1"), claim("batch2")}) == nil {
		t.Fatal("oversize batch admitted")
	}
	claims, _ = s.ResourceClaims(ctx, "")
	if len(claims) != 0 {
		t.Fatal("failed batch leaked reservations")
	}
}
