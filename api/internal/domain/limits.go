package domain

import "fmt"

// TierLimits are the ceilings one app tier comes with: what a task may be
// sized to, how many jobs an app may schedule, and what its database
// comes with. They are the platform's plan, in Railway's sense: nothing
// here is raised by asking us, it is raised by moving the app to a tier
// that allows more.
type TierLimits struct {
	// MaxCPU and MaxMemoryMB are the largest task the tier runs, in
	// Fargate CPU units and MiB.
	MaxCPU      int
	MaxMemoryMB int
	// MaxReplicas is how many copies of the task may run at once.
	MaxReplicas int
	// MaxJobs is how many scheduled jobs one app may have.
	MaxJobs int
	// DBConnections is the CONNECTION LIMIT the app's database role gets,
	// DBStorageGB how much data its database holds before it turns
	// read-only. Both feed provision.Limits at provision time.
	DBConnections int
	DBStorageGB   int
}

// tierLimits is the table. Standard is what every app had before tiers
// carried limits; reliable is the tier an app moves to for more.
var tierLimits = map[AppTier]TierLimits{
	TierStandard: {MaxCPU: 1024, MaxMemoryMB: 2048, MaxReplicas: 2, MaxJobs: 10, DBConnections: 10, DBStorageGB: 2},
	TierReliable: {MaxCPU: 2048, MaxMemoryMB: 4096, MaxReplicas: 4, MaxJobs: 20, DBConnections: 20, DBStorageGB: 10},
}

// LimitsFor is the ceiling table for a tier. An empty or unknown tier
// reads as standard, which is what an app with no tier stored runs on.
func LimitsFor(t AppTier) TierLimits {
	if l, ok := tierLimits[t]; ok {
		return l
	}
	return tierLimits[TierStandard]
}

// Tiers are the tiers in the order the UI shows them.
var Tiers = []AppTier{TierStandard, TierReliable}

// NextTier is the tier above t, or "" when t is already the largest. It is
// what a "you are at the ceiling" message points at.
func NextTier(t AppTier) AppTier {
	if t == TierStandard {
		return TierReliable
	}
	return ""
}

// RaiseTier names the tier that allows more of whatever the caller just
// hit, so no ceiling message ever ends in "ask us".
func RaiseTier(t AppTier) string { return raise(t) }

func raise(t AppTier) string {
	if next := NextTier(t); next != "" {
		return fmt.Sprintf(" The %s tier allows more; change the tier on the app's Settings tab.", next)
	}
	return " That is the largest tier."
}

// fargateSizes are the CPU/memory pairings Fargate accepts, before the
// tier's ceilings are applied.
var fargateSizes = map[int][]int{
	256:  {512, 1024, 2048},
	512:  {1024, 2048, 4096},
	1024: {2048, 4096},
	2048: {4096},
}

// SizesFor is the CPU units a tier allows, each with the memory sizes
// that go with it. The API hands it to the UI so the sizing control only
// ever offers what will be accepted.
func SizesFor(t AppTier) map[int][]int {
	l := LimitsFor(t)
	out := map[int][]int{}
	for cpu, mems := range fargateSizes {
		if cpu > l.MaxCPU {
			continue
		}
		var allowed []int
		for _, m := range mems {
			if m <= l.MaxMemoryMB {
				allowed = append(allowed, m)
			}
		}
		if len(allowed) > 0 {
			out[cpu] = allowed
		}
	}
	return out
}
