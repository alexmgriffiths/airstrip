package domain

import (
	"strings"
	"testing"
)

// The table is the product's plan, so it is worth stating outright: the
// standard tier keeps the numbers every app had before tiers carried
// limits, and the reliable tier is what raising one means.
func TestTierLimitsTable(t *testing.T) {
	std := LimitsFor(TierStandard)
	if std != (TierLimits{MaxCPU: 1024, MaxMemoryMB: 2048, MaxReplicas: 2, MaxJobs: 10, DBConnections: 10, DBStorageGB: 2}) {
		t.Fatalf("standard: %+v", std)
	}
	rel := LimitsFor(TierReliable)
	if rel != (TierLimits{MaxCPU: 2048, MaxMemoryMB: 4096, MaxReplicas: 4, MaxJobs: 20, DBConnections: 20, DBStorageGB: 10}) {
		t.Fatalf("reliable: %+v", rel)
	}
	// An app stored before tiers had limits reads as standard.
	if LimitsFor("") != std || LimitsFor("nonsense") != std {
		t.Fatal("an unknown tier must read as standard")
	}
	if NextTier(TierStandard) != TierReliable || NextTier(TierReliable) != "" {
		t.Fatal("next tier")
	}
}

func TestValidateSizingScalesWithTier(t *testing.T) {
	// What each tier takes, and what it refuses.
	ok := map[AppTier][][3]int{
		TierStandard: {{256, 512, 1}, {512, 2048, 2}, {1024, 2048, 0}},
		TierReliable: {{1024, 4096, 3}, {2048, 4096, 4}, {512, 4096, 1}, {256, 512, 1}},
	}
	bad := map[AppTier][][3]int{
		TierStandard: {{2048, 4096, 1}, {1024, 4096, 1}, {256, 512, 3}, {512, 4096, 1}},
		TierReliable: {{2048, 8192, 1}, {256, 4096, 1}, {256, 512, 5}, {4096, 8192, 1}},
	}
	for tier, cases := range ok {
		for _, c := range cases {
			if err := ValidateSizing(tier, c[0], c[1], c[2]); err != nil {
				t.Errorf("%s %v should be valid: %v", tier, c, err)
			}
		}
	}
	for tier, cases := range bad {
		for _, c := range cases {
			if err := ValidateSizing(tier, c[0], c[1], c[2]); err == nil {
				t.Errorf("%s %v should be refused", tier, c)
			}
		}
	}
	// An empty tier is held to the standard ceilings.
	if err := ValidateSizing("", 1024, 4096, 1); err == nil {
		t.Fatal("an app with no tier must be held to the standard ceilings")
	}
}

// Nothing that refuses a customer for being at a ceiling may send them to
// us: the message says which tier allows more, and how to change it.
func TestCeilingMessagesNameTheTier(t *testing.T) {
	for _, c := range [][3]int{{2048, 4096, 1}, {1024, 4096, 1}, {256, 512, 3}} {
		err := ValidateSizing(TierStandard, c[0], c[1], c[2])
		if err == nil {
			t.Fatalf("%v should be refused", c)
		}
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "reliable") {
			t.Errorf("%v: %q does not name the tier that allows more", c, err)
		}
		for _, banned := range []string{"ask the", "ask them", "ask an admin", "contact", "support"} {
			if strings.Contains(msg, banned) {
				t.Errorf("%v: %q sends the customer to us", c, err)
			}
		}
	}
	// At the largest tier there is nothing to point at, and the message
	// says so instead of inventing somebody to write to.
	err := ValidateSizing(TierReliable, 256, 512, 9)
	if err == nil || !strings.Contains(err.Error(), "largest tier") {
		t.Fatalf("reliable ceiling: %v", err)
	}
}

func TestSizesForOffersOnlyWhatIsAccepted(t *testing.T) {
	for _, tier := range Tiers {
		for cpu, mems := range SizesFor(tier) {
			for _, mem := range mems {
				if err := ValidateSizing(tier, cpu, mem, 1); err != nil {
					t.Errorf("%s offers %d/%d but refuses it: %v", tier, cpu, mem, err)
				}
			}
		}
	}
	if _, ok := SizesFor(TierStandard)[2048]; ok {
		t.Fatal("the standard tier must not offer 2048 CPU units")
	}
	if mems := SizesFor(TierStandard)[1024]; len(mems) != 1 || mems[0] != 2048 {
		t.Fatalf("standard 1024 CPU units: %v", mems)
	}
}
