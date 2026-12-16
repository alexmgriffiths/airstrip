package domain

import "time"

// ResourceClaim is durable intent recorded before a provider mutation. Claims
// survive app/deployment deletion and are released only after verified cleanup.
type ResourceClaim struct {
	ID           string
	AppID        string
	WorkspaceID  string
	DeploymentID string
	Region       string
	Kind         string
	Name         string
	Units        map[string]int64
	State        string
	CreatedAt    time.Time
}

type QuotaSnapshot struct {
	ObservedAt time.Time
	Limits     map[string]int64
	Used       map[string]int64
}
