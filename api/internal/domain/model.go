// Package domain holds the control plane's core types. Persistence, AWS and
// GitHub concerns live in other packages and map to/from these.
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// User is someone who signed in through Google SSO on the allowed domain.
type User struct {
	ID        string
	Email     string
	Name      string
	Role      Role
	CreatedAt time.Time
	LastSeen  time.Time
}

type Role string

const (
	// RoleMember can create and manage their own apps.
	RoleMember Role = "member"
	// RoleAdmin can see and manage every app, and change platform settings.
	RoleAdmin Role = "admin"
)

func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// App is one deployable GitHub repository. Its name is the DNS label:
// {Name}.{BaseDomain}. Names are immutable after creation because the
// CloudFormation stack, ECR repo, log group and SSM prefix all derive from it.
type App struct {
	ID             string
	Name           string // DNS label: [a-z0-9-]{3,40}, unique
	OwnerID        string
	OwnerEmail     string // denormalized for display
	RepoID         int64  // GitHub repository id (stable across renames)
	RepoFullName   string // "fufild/some-app", refreshed from webhooks
	InstallationID int64  // GitHub App installation that grants us access
	DefaultBranch  string

	// Build plan; seeded by detect, editable by the owner.
	Framework    string
	Builder      Builder
	BuildCommand string
	StartCommand string
	OutputDir    string
	Port         int
	HealthPath   string
	RootDir      string // subdirectory for monorepos, "" = repo root

	// Runtime sizing. Hard ceilings are enforced server-side.
	CPU      int // Fargate CPU units, default 256
	MemoryMB int // default 512
	Replicas int // default 1, max 2

	RulePriority int  // ALB listener rule priority, allocated at creation
	HasDatabase  bool // a database + role were provisioned on the shared Postgres
	HasCache     bool // a Redis sidecar runs in the task, reachable at localhost:6379
	RequireAuth  bool // ALB requires a fufild.com Google sign-in before forwarding

	HasStorage           bool // a private S3 bucket exists for the app
	StorageRetentionDays int  // objects expire after this many days; 0 = keep forever
	Notify               bool // deployment events go to the sandbox Slack channel

	Kind AppKind      // web (always on, has an address) or job (runs on a schedule)
	Job  *JobSchedule // the schedule, for job apps

	// ConfigManaged names the settings the repo's runway.json sets on every
	// deployment; Settings shows them as owned by the file.
	ConfigManaged []string

	IconType string // MIME type of the stored repo favicon; "" when there is none
	// A push that arrived during a rollout; deployed when the rollout ends.
	PendingSHA     string
	PendingMessage string

	Status    AppStatus
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Builder string

const (
	BuilderDockerfile Builder = "dockerfile"
	BuilderBuildpacks Builder = "buildpacks"
	BuilderStatic     Builder = "static"
)

func (b Builder) Valid() bool {
	switch b {
	case BuilderDockerfile, BuilderBuildpacks, BuilderStatic:
		return true
	}
	return false
}

// AppKind is what an app is: a website that is always on, or a job whose
// start command runs on a schedule and exits.
type AppKind string

const (
	AppKindWeb AppKind = "web"
	AppKindJob AppKind = "job"
)

// JobAppRunName is the reserved job name that holds a job app's schedule.
const JobAppRunName = "run"

// JobSchedule is a job app's schedule, read alongside the app.
type JobSchedule struct {
	Schedule       string
	ScheduleExpr   string
	ScheduleText   string
	TimeoutMinutes int
	Enabled        bool
}

type AppStatus string

const (
	AppStatusNew      AppStatus = "new"      // created, never deployed
	AppStatusActive   AppStatus = "active"   // stack exists
	AppStatusDeleting AppStatus = "deleting" // stack deletion in progress
)

// Deployment is one attempt to take a commit live. Build and rollout are
// tracked on the same record so the UI can show a single timeline.
type Deployment struct {
	ID            string
	AppID         string
	Number        int // monotonically increasing per app; shown in the UI
	CommitSHA     string
	CommitMessage string
	Trigger       Trigger
	TriggeredBy   string // email for manual, "github" for pushes

	// Build phase (CodeBuild)
	BuildID     string
	BuildStatus Phase
	ImageURI    string // {registry}/{app}@sha256:... once pushed
	ScanPassed  *bool  // Trivy gate; nil until the scan ran
	// ScanFindings is what the gate reported, read back from the build log:
	// every blocking finding, plus any an admin allowed. Empty for a clean scan.
	ScanFindings []ScanFinding

	// Rollout phase (CloudFormation / ECS)
	RolloutStatus Phase
	StackEvent    string // last CloudFormation status reason, for the UI
	Superseded    bool   // a newer deployment went live after this one

	StartedAt  time.Time
	FinishedAt *time.Time
}

// Status collapses the two phases into the single state the UI shows.
func (d Deployment) Status() DeploymentStatus {
	switch {
	case d.BuildStatus == PhaseFailed || d.RolloutStatus == PhaseFailed:
		return StatusFailed
	case d.RolloutStatus == PhaseSucceeded && d.Superseded:
		return StatusSuperseded
	case d.RolloutStatus == PhaseSucceeded:
		return StatusLive
	case d.RolloutStatus == PhaseRunning:
		return StatusDeploying
	case d.BuildStatus == PhaseRunning:
		return StatusBuilding
	default:
		return StatusQueued
	}
}

// InProgress reports whether the worker still has something to do.
func (d Deployment) InProgress() bool { return d.FinishedAt == nil }

type DeploymentStatus string

const (
	StatusQueued     DeploymentStatus = "queued"
	StatusBuilding   DeploymentStatus = "building"
	StatusDeploying  DeploymentStatus = "deploying"
	StatusLive       DeploymentStatus = "live"
	StatusFailed     DeploymentStatus = "failed"
	StatusSuperseded DeploymentStatus = "superseded"
)

type Trigger string

const (
	TriggerPush     Trigger = "push"
	TriggerManual   Trigger = "manual"
	TriggerRollback Trigger = "rollback"
)

type Phase string

const (
	PhasePending   Phase = "pending"
	PhaseRunning   Phase = "running"
	PhaseSucceeded Phase = "succeeded"
	PhaseFailed    Phase = "failed"
	PhaseSkipped   Phase = "skipped"
)

// EnvVar is a reference to an SSM SecureString, never the value. The control
// plane writes values straight to SSM and only ever stores the key name and
// who changed it.
type EnvVar struct {
	AppID     string
	Key       string
	UpdatedBy string
	UpdatedAt time.Time
}

// AuditEvent is one row of the platform-wide audit trail.
type AuditEvent struct {
	ID         int64
	At         time.Time
	ActorID    string
	ActorEmail string
	Action     string
	AppID      string
	AppName    string
	Detail     map[string]any
}

// Resource limits every app is held to regardless of what the UI sends.
const (
	DefaultCPU      = 256
	DefaultMemoryMB = 512
	DefaultReplicas = 1
	DefaultPort     = 8080
	MaxMemoryMB     = 2048
	MinMemoryMB     = 512
	MaxReplicas     = 2
	MinPort         = 1024
	MaxPort         = 65535

	// FirstRulePriority leaves room below for platform-owned rules
	// (the control plane itself is priority 1).
	FirstRulePriority = 100
)

var (
	appNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)
	envKeyRe  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

	// reservedNames can never be app names: they are platform hostnames or
	// would be confusing next to them.
	reservedNames = map[string]bool{
		"runway": true, "api": true, "www": true, "admin": true, "app": true,
		"sandbox": true, "control-plane": true, "build": true, "status": true,
	}
)

func ValidAppName(name string) error {
	if !appNameRe.MatchString(name) {
		return errors.New("name must be 3-40 characters of lowercase letters, digits and hyphens, starting and ending with a letter or digit")
	}
	if reservedNames[name] {
		return fmt.Errorf("%q is reserved", name)
	}
	return nil
}

func ValidEnvKey(key string) error {
	if !envKeyRe.MatchString(key) {
		return fmt.Errorf("%q is not a valid variable name (UPPER_SNAKE_CASE, max 64 chars)", key)
	}
	switch key {
	case "PORT", "DATABASE_URL", "REDIS_URL", "S3_BUCKET", "S3_REGION":
		return fmt.Errorf("%s is managed by the platform", key)
	}
	return nil
}

// Slugify turns a repository name into a candidate app name.
func Slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	lastDash := true
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if len(out) < 3 {
		out = out + "-app"
	}
	return out
}

// ValidateSizing clamps and validates runtime sizing. It returns an error for
// values outside the allowed set rather than silently changing them, so the
// UI can tell the user what it is refusing.
func ValidateSizing(cpu, memoryMB, replicas int) error {
	// Fargate allows only these pairings (capped at MaxMemoryMB).
	allowed := map[int][]int{
		256:  {512, 1024, 2048},
		512:  {1024, 2048},
		1024: {2048},
	}
	sizes, ok := allowed[cpu]
	if !ok {
		return errors.New("cpu must be 256, 512 or 1024")
	}
	valid := false
	for _, m := range sizes {
		if m == memoryMB {
			valid = true
		}
	}
	if !valid {
		return fmt.Errorf("memory for %d CPU units must be one of %v MiB", cpu, sizes)
	}
	if replicas < 0 || replicas > MaxReplicas {
		return fmt.Errorf("replicas must be between 0 and %d", MaxReplicas)
	}
	return nil
}

// StorageRetentionOptions are the retention windows the UI offers, in days.
// 0 means keep forever, for apps that outgrow "sandbox" without ever
// holding customer data.
var StorageRetentionOptions = []int{30, 90, 365, 0}

func ValidRetention(days int) error {
	for _, d := range StorageRetentionOptions {
		if d == days {
			return nil
		}
	}
	return fmt.Errorf("retention must be one of %v days (0 = forever)", StorageRetentionOptions)
}

func ValidPort(p int) error {
	if p < MinPort || p > MaxPort {
		return fmt.Errorf("port must be between %d and %d", MinPort, MaxPort)
	}
	return nil
}

// --- scheduled jobs ----------------------------------------------------------

// CronJob runs a command inside the app's own image on a schedule, as a
// one-off task: same image, same variables, same database, nothing shared
// with the running service. Railway's cron model, in ECS terms.
type CronJob struct {
	ID             string
	AppID          string
	Name           string // slug, unique per app; part of the schedule name
	Schedule       string // what the user typed
	ScheduleExpr   string // EventBridge form: cron(...) or rate(...)
	ScheduleText   string // "every weekday at 09:00 UTC"
	Command        string // run inside the app container
	TimeoutMinutes int    // the control plane stops a run that outlives this
	Enabled        bool
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type CronRunStatus string

const (
	CronRunRunning   CronRunStatus = "running"
	CronRunSucceeded CronRunStatus = "succeeded"
	CronRunFailed    CronRunStatus = "failed"
	CronRunTimedOut  CronRunStatus = "timed_out"
	CronRunStopped   CronRunStatus = "stopped" // stopped by ECS for a reason other than exit or timeout
)

// CronRun is one execution of a job: an ECS task the watcher follows to its end.
type CronRun struct {
	TaskARN     string
	AppID       string
	JobName     string
	Trigger     string // "schedule" or "manual"
	TriggeredBy string // email for manual runs, "scheduler" otherwise
	Status      CronRunStatus
	ExitCode    *int
	Reason      string
	StartedAt   time.Time
	StoppedAt   *time.Time
}

// TaskID is the last segment of the task ARN: what the log stream is named after.
func (r CronRun) TaskID() string {
	if i := strings.LastIndex(r.TaskARN, "/"); i >= 0 {
		return r.TaskARN[i+1:]
	}
	return r.TaskARN
}
