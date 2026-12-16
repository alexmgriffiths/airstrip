package domain

import "time"

// AppTier is what an app's tasks run on. Standard is Fargate Spot: the
// same isolation at roughly a third of the price, and a task can be
// reclaimed and restarted by ECS. Reliable is on-demand Fargate.
type AppTier string

const (
	TierStandard AppTier = "standard"
	TierReliable AppTier = "reliable"
)

func (t AppTier) Valid() bool { return t == TierStandard || t == TierReliable }

// DefaultCapUSD is the monthly spending cap a workspace starts with.
const DefaultCapUSD = 25

// WorkspaceBilling is what the control plane keeps about a workspace's
// card and cap. The card itself lives with Stripe; only what the Billing
// page shows is stored here. A workspace with no row reads back as the
// zero value with the default cap.
type WorkspaceBilling struct {
	AllowOverages    bool
	BillingStartedAt *time.Time
	CancelledAt      *time.Time
	SuspendedReason  string
	SuspendedAt      *time.Time
	ResumeRequested  bool
	WorkspaceID      string
	StripeCustomerID string
	PaymentMethod    *PaymentMethod // nil until a card is on file
	CapUSD           int
	Exempt           bool // the gate never blocks this workspace
	UpdatedAt        time.Time
}

type UsageFreshness struct {
	Source        string     `json:"source"`
	ObservedUntil *time.Time `json:"observedUntil"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Status        string     `json:"status"`
}

// PaymentMethod is the card on file, as shown on the Billing page.
type PaymentMethod struct {
	ID       string // Stripe payment method id
	Brand    string // "visa", "mastercard", ...
	Last4    string
	ExpMonth int
	ExpYear  int
}

// UsageSummary is metered task-hours for one tier and CPU size over a
// period, as the store sums them.
type UsageSummary struct {
	Tier  AppTier
	CPU   int
	Hours float64
}

// UsageEvent is a trusted provider observation, never a client-supplied price.
// ID identifies the source interval or operation so retries cannot bill twice.
type UsageEvent struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"-"`
	AppID       string         `json:"appId"`
	Metric      string         `json:"metric"`
	OccurredAt  time.Time      `json:"occurredAt"`
	Quantity    float64        `json:"quantity"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}
type UsageLine struct {
	Metric    string  `json:"metric"`
	Quantity  float64 `json:"quantity"`
	AmountUSD float64 `json:"amountUSD"`
	Unpriced  bool    `json:"unpriced"`
}
type Invoice struct {
	ID          string      `json:"id"`
	WorkspaceID string      `json:"-"`
	PeriodStart time.Time   `json:"periodStart"`
	PeriodEnd   time.Time   `json:"periodEnd"`
	CustomerID  string      `json:"-"`
	AmountCents int64       `json:"amountCents"`
	Lines       []UsageLine `json:"lines"`
	StripeID    string      `json:"-"`
	Status      string      `json:"status"`
	HostedURL   string      `json:"hostedURL,omitempty"`
	LastError   string      `json:"-"`
	CreatedAt   time.Time   `json:"createdAt"`
}
