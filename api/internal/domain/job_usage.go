package domain

import "time"

// JobUsage is trusted, sanitized terminal task evidence. Never store the raw
// ECS event: task overrides can include customer environment variables.
type JobUsage struct {
	TaskARN   string    `json:"taskArn"`
	CPU       int       `json:"cpu"`
	CreatedAt time.Time `json:"createdAt"`
	StartedAt time.Time `json:"startedAt"`
	StoppedAt time.Time `json:"stoppedAt"`
}
