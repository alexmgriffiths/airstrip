// Package domain holds the control plane's core types. Persistence, AWS and
// GitHub concerns live in other packages and map to/from these.
package domain

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// User is someone who signed in with GitHub. Roles live on workspace
// memberships; the one platform-level right is the operator flag.
type User struct {
	ID        string
	GitHubID  int64
	Login     string // GitHub login
	Email     string // primary verified email at the last sign-in
	Name      string
	AvatarURL string
	Operator  bool // runs the platform: sees every workspace, sets the scan allow list, lifts databases
	// CurrentWorkspaceID is the workspace the user is working in, kept on the
	// row so the choice survives a new session.
	CurrentWorkspaceID string
	CreatedAt          time.Time
	LastSeen           time.Time

	// Request-scoped, never persisted: the workspace the request is acting
	// in and the caller's role there. Set by the auth middleware.
	WorkspaceID string
	Role        WorkspaceRole
}

// WorkspaceRole is what a member may do in one workspace.
type WorkspaceRole string

const (
	// RoleOwner can do everything an admin can, plus change owners and
	// remove members. A workspace always keeps at least one owner.
	RoleOwner WorkspaceRole = "owner"
	// RoleAdmin manages the workspace's settings: notifications, members
	// and invites, and can make an app public.
	RoleAdmin WorkspaceRole = "admin"
	// RoleMember creates and manages apps.
	RoleMember WorkspaceRole = "member"
)

func (r WorkspaceRole) Valid() bool {
	return r == RoleOwner || r == RoleAdmin || r == RoleMember
}

// CanManageWorkspace reports whether the caller is an admin or owner of the
// workspace the request acts in.
func (u User) CanManageWorkspace() bool { return u.Role == RoleOwner || u.Role == RoleAdmin }

// IsOwner reports whether the caller owns the workspace the request acts in.
func (u User) IsOwner() bool { return u.Role == RoleOwner }

// Workspace is the customer boundary: apps, members, audit trail and
// notifications all belong to one.
type Workspace struct {
	ID        string
	Slug      string
	Name      string
	CreatedBy string
	CreatedAt time.Time

	// ScanVulnerabilities and ScanSecrets are what the security scan does
	// with each class of finding for this workspace's apps: "warn" reports
	// them on the deployment, "block" stops the deployment. Vulnerabilities
	// warn by default; secrets block by default.
	ScanVulnerabilities ScanPolicy
	ScanSecrets         ScanPolicy
}

// ScanPolicyFor is the workspace's setting for one class, falling back to
// the default when nothing valid is stored.
func (w Workspace) ScanPolicyFor(c ScanClass) ScanPolicy {
	p := w.ScanVulnerabilities
	if c == ScanSecrets {
		p = w.ScanSecrets
	}
	if !p.Valid() {
		return DefaultScanPolicy(c)
	}
	return p
}

// Membership ties a user to a workspace with a role.
type Membership struct {
	WorkspaceID string
	UserID      string
	Role        WorkspaceRole
	JoinedAt    time.Time
}

// WorkspaceWithRole is a workspace as one member sees it.
type WorkspaceWithRole struct {
	Workspace
	Role WorkspaceRole
}

// Member is a membership joined with the user it belongs to, for listing.
type Member struct {
	Membership
	Login     string
	Email     string
	Name      string
	AvatarURL string
}

// Invite is a one-time invitation to a workspace. The token is handed out
// once at creation; only its hash is stored.
type Invite struct {
	ID          string
	WorkspaceID string
	Email       string
	Role        WorkspaceRole
	InvitedBy   string // email of the inviter
	CreatedAt   time.Time
	ExpiresAt   time.Time
	AcceptedAt  *time.Time
}

// InviteTTL is how long an invitation link stays valid.
const InviteTTL = 7 * 24 * time.Hour

func (i Invite) Expired(now time.Time) bool { return !now.Before(i.ExpiresAt) }

// App is one deployable GitHub repository in a workspace. Its slug is the
// infrastructure name: {Slug}.{BaseDomain}, the CloudFormation stack, ECR
// repo, log group, SSM prefix and database all derive from it, so it is
// immutable and unique across the platform. Name is what people see and is
// unique per workspace.
type App struct {
	ResourceGeneration string `json:"resourceGeneration,omitempty"`
	ID                 string
	WorkspaceID        string
	Name               string // display name: [a-z0-9-]{3,40}, unique per workspace
	Slug               string // infrastructure name: {name}-{4 random chars}, unique everywhere
	OwnerID            string
	OwnerEmail         string // denormalized for display
	RepoID             int64  // GitHub repository id (stable across renames)
	RepoFullName       string // "org/some-app", refreshed from webhooks
	InstallationID     int64  // GitHub App installation that grants us access
	DefaultBranch      string

	// Build plan; seeded by detect, editable by the owner.
	Framework    string
	Builder      Builder
	BuildCommand string
	StartCommand string
	OutputDir    string
	Port         int
	HealthPath   string
	RootDir      string // subdirectory for monorepos, "" = repo root

	// Runtime sizing. The ceilings come from the app's tier (TierLimits)
	// and are enforced server-side.
	CPU      int // Fargate CPU units, default 256
	MemoryMB int // default 512
	Replicas int // default 1

	RulePriority int  // ALB listener rule priority, allocated at creation
	HasDatabase  bool // a database + role were provisioned on the shared Postgres
	HasCache     bool // a Redis sidecar runs in the task, reachable at localhost:6379
	RequireAuth  bool // ALB requires a sign-in through the identity broker before forwarding

	HasStorage           bool // a private S3 bucket exists for the app
	StorageRetentionDays int  // objects expire after this many days; 0 = keep forever
	Notify               bool // deployment events go to the workspace's Slack channel

	Kind AppKind      // web (always on, has an address) or job (runs on a schedule)
	Job  *JobSchedule // the schedule, for job apps
	Tier AppTier      // standard (Fargate Spot, the default) or reliable (on-demand Fargate); priced differently

	// Runtime is how the app is built, deployed and served: static files on
	// the CDN, the framework's functions, or a container. Chosen from the
	// framework at creation and on every deployment (DetectedRuntime says
	// what the repository fits; RuntimeReason says why, in plain words);
	// the repo's settings file and Settings can override it.
	Runtime         Runtime
	DetectedRuntime Runtime
	RuntimeReason   string
	// RuntimeNotice is a message the owner has not dismissed yet: a
	// deployment moved the app to a container because the repository needs
	// one. "" when there is nothing to say.
	RuntimeNotice   string
	RuntimeNoticeAt *time.Time
	// StaticMode says how a static site's paths resolve: "spa" sends every
	// extensionless path to index.html (Vite, Create React App); "pages"
	// maps /about to /about/index.html (Astro, a Next.js export).
	StaticMode string
	// ShapeHash is the hash of the app's stack shape at the last stack
	// operation. A deployment whose rendered shape matches skips
	// CloudFormation and changes the image or code directly.
	ShapeHash string
	// TenantID is the app's CloudFront distribution tenant (its hostname at
	// the edge), "" until created.
	TenantID string

	// ConfigManaged names the settings the repo's settings file ({platform}.json) sets on every
	// deployment; Settings shows them as owned by the file.
	ConfigManaged []string

	IconType string // MIME type of the stored repo favicon; "" when there is none
	// A push that arrived during a rollout; deployed when the rollout ends.
	PendingSHA     string
	PendingMessage string

	// Where the app's database stands with the guard (internal/dbguard).
	DBState       DBState // ok | notice | cooldown | suspended
	DBStateUntil  *time.Time
	DBStateReason string // owner-facing, plain English, with the numbers
	DBReadOnly    bool   // at the storage cap; writes fail until data is removed
	DBSizeBytes   int64
	DBMeasuredAt  *time.Time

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

// Runtime is how an app is deployed and served. The three share nothing
// below the build trigger: each has its own build path, deploy step and
// way of being reached.
//
//   - static: the built files on the CDN. Nothing runs.
//   - serverless: the framework adapter's output, assets on the CDN and
//     the server as functions that run per request and cost nothing idle.
//   - container: an image on Fargate behind the load balancer, as every
//     app ran before runtimes existed.
type Runtime string

const (
	RuntimeStatic     Runtime = "static"
	RuntimeServerless Runtime = "serverless"
	RuntimeContainer  Runtime = "container"
)

// Runtimes are the runtimes in the order the UI shows them.
var Runtimes = []Runtime{RuntimeStatic, RuntimeServerless, RuntimeContainer}

func (r Runtime) Valid() bool {
	switch r {
	case RuntimeStatic, RuntimeServerless, RuntimeContainer:
		return true
	}
	return false
}

// OrDefault reads an unset runtime as container: what every app was
// before the column existed.
func (r Runtime) OrDefault() Runtime {
	if r == "" {
		return RuntimeContainer
	}
	return r
}

// Label is the customer-facing word for the runtime, the one the rest of
// the industry uses so there is less to learn.
func (r Runtime) Label() string {
	switch r.OrDefault() {
	case RuntimeStatic:
		return "Static site"
	case RuntimeServerless:
		return "Serverless"
	}
	return "Container"
}

// HasServer reports whether something of the app's runs on the platform
// (logs to read, variables to hand it, a database it can reach).
func (r Runtime) HasServer() bool { return r.OrDefault() != RuntimeStatic }

// Static path resolution modes (App.StaticMode).
const (
	StaticModeSPA   = "spa"   // extensionless paths fall back to index.html
	StaticModePages = "pages" // /about resolves to /about/index.html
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

// DBState is the rung the database guard has an app's database on.
type DBState string

const (
	DBStateOK        DBState = "ok"
	DBStateNotice    DBState = "notice"    // the owner was told; nothing changed yet
	DBStateCooldown  DBState = "cooldown"  // one connection for an hour
	DBStateSuspended DBState = "suspended" // no connections until an admin lifts it
)

type AppStatus string

const (
	AppStatusNew      AppStatus = "new"      // created, never deployed
	AppStatusActive   AppStatus = "active"   // stack exists
	AppStatusDeleting AppStatus = "deleting" // stack deletion in progress
)

// Deployment is one attempt to take a commit live. Build and rollout are
// tracked on the same record so the UI can show a single timeline.
// Execution persists the exact external operation and build inputs being driven.
type Execution struct {
	RolloutJobs            []CronJob         `json:"rolloutJobs,omitempty"`
	GenerationPlanned      bool              `json:"generationPlanned,omitempty"`
	NewGeneration          bool              `json:"newGeneration,omitempty"`
	CandidatePriority      int               `json:"candidatePriority,omitempty"`
	PublicationPhase       string            `json:"publicationPhase,omitempty"`
	PreviousRootTemplate   string            `json:"previousRootTemplate,omitempty"`
	PublicationTemplate    string            `json:"publicationTemplate,omitempty"`
	PublicationError       string            `json:"publicationError,omitempty"`
	PreviousDeploymentID   string            `json:"previousDeploymentId,omitempty"`
	RuntimeEnvHash         string            `json:"runtimeEnvHash,omitempty"`
	BackgroundSeeded       bool              `json:"backgroundSeeded,omitempty"`
	RuntimeConfigPrefix    string            `json:"runtimeConfigPrefix,omitempty"`
	RuntimeKeys            []string          `json:"runtimeKeys,omitempty"`
	ResourcesPrunedAt      *time.Time        `json:"resourcesPrunedAt,omitempty"`
	BuildApp               *App              `json:"buildApp,omitempty"`
	BuildEnvironment       map[string]string `json:"buildEnvironment,omitempty"`
	RolloutApp             *App              `json:"rolloutApp,omitempty"`
	RolloutStartedAt       time.Time         `json:"rolloutStartedAt,omitempty"`
	CancelReason           string            `json:"cancelReason,omitempty"`
	BuildKey               string            `json:"buildKey,omitempty"`
	Runtime                Runtime           `json:"runtime,omitempty"`
	ConfigHash             string            `json:"configHash,omitempty"`
	TaskDefinition         string            `json:"taskDefinition,omitempty"`
	PreviousTaskDefinition string            `json:"previousTaskDefinition,omitempty"`
	StackShape             string            `json:"stackShape,omitempty"`
	RolloutDriver          string            `json:"rolloutDriver,omitempty"`
	Release                map[string]string `json:"release,omitempty"`
}

type Deployment struct {
	Execution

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
	// every finding that stopped the build and every one only warned about.
	// Empty for a clean scan.
	ScanFindings []ScanFinding
	// ScanBlocked names the class of finding that stopped this deployment at
	// the security scan; "" when the scan did not stop it. Secrets are named
	// first when both classes stopped it, and the rebuild an override starts
	// names the other, so each class is its own decision.
	ScanBlocked ScanClass
	// ScanWarnOnly is the classes a workspace admin demoted to "warn" for
	// this one build with an override. It never changes what the workspace
	// does on the next push.
	ScanWarnOnly []ScanClass

	// Artifact is what a static or serverless build uploaded: the S3 prefix
	// {slug}/{sha} under the sites bucket. "" for a container deployment,
	// whose ImageURI is the artifact. Output is one line about what the
	// build produced ("214 files · 3.1 MB"), shown on the deployment.
	Artifact string
	Output   string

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

// AuditEvent is one row of the audit trail. WorkspaceID is empty only for
// platform-level rows (operator actions with no workspace).
type AuditEvent struct {
	ID          int64
	At          time.Time
	WorkspaceID string
	ActorID     string
	ActorEmail  string
	Action      string
	AppID       string
	AppName     string
	Detail      map[string]any
}

// Resource limits every app is held to regardless of what the UI sends.
// The ceilings scale with the app's tier and live in TierLimits; what is
// here is where an app starts and the bounds no tier changes.
const (
	DefaultCPU      = 256
	DefaultMemoryMB = 512
	DefaultReplicas = 1
	DefaultPort     = 8080
	MinMemoryMB     = 512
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
	// ReserveName adds the platform's own slug at boot.
	reservedNames = map[string]bool{
		"api": true, "www": true, "admin": true, "app": true,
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

// slugSuffixLen is how many random characters follow the name in a slug.
const slugSuffixLen = 4

// maxSlugBase keeps a slug within the 40 characters a name may have, so
// everything sized for names (role names, bucket names) still fits.
const maxSlugBase = 40 - slugSuffixLen - 1

// NewAppSlug derives the infrastructure name for an app: the name (trimmed
// so the whole slug fits in 40 characters) plus a dash and four random
// lowercase base-36 characters, e.g. "api-7f3k".
func NewAppSlug(name string) string {
	base := name
	if len(base) > maxSlugBase {
		base = strings.TrimRight(base[:maxSlugBase], "-")
	}
	return base + "-" + randomBase36(slugSuffixLen)
}

const base36 = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomBase36(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = base36[int(b[i])%len(base36)]
	}
	return string(b)
}

var workspaceSlugRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// ValidWorkspaceName checks the display name of a workspace.
func ValidWorkspaceName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("name is empty")
	}
	if len(name) > 60 {
		return errors.New("name is too long (60 characters at most)")
	}
	return nil
}

// WorkspaceSlug turns a name (or a GitHub login) into a workspace slug.
func WorkspaceSlug(s string) string {
	out := Slugify(s)
	out = strings.TrimSuffix(out, "-app")
	if out == "" {
		out = "workspace"
	}
	if !workspaceSlugRe.MatchString(out) {
		out = "workspace"
	}
	return out
}

// ValidEmail is the loosest useful check for an invitation address.
func ValidEmail(email string) error {
	email = strings.TrimSpace(email)
	at := strings.IndexByte(email, '@')
	if at <= 0 || at == len(email)-1 || strings.ContainsAny(email, " \t\n") || len(email) > 254 {
		return errors.New("that is not an email address")
	}
	return nil
}

func ValidEnvKey(key string) error {
	if !envKeyRe.MatchString(key) {
		return fmt.Errorf("%q is not a valid variable name (UPPER_SNAKE_CASE, max 64 chars)", key)
	}
	if strings.HasPrefix(key, "AWS_") || strings.HasPrefix(key, "PLATFORM_") || strings.HasPrefix(key, "CODEBUILD_") || key == "GITHUB_TOKEN" || key == "BUILD_VARS" {
		return fmt.Errorf("%s is managed by the platform", key)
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

// ValidateSizing validates runtime sizing against what the app's tier
// allows. It returns an error for values outside the allowed set rather
// than silently changing them, so the UI can tell the user what it is
// refusing — and, where the tier is what stands in the way, which tier
// allows more.
func ValidateSizing(tier AppTier, cpu, memoryMB, replicas int) error {
	if tier == "" {
		tier = TierStandard
	}
	l := LimitsFor(tier)
	sizes, ok := SizesFor(tier)[cpu]
	if !ok {
		if _, real := fargateSizes[cpu]; real && cpu > l.MaxCPU {
			return fmt.Errorf("%d CPU units is above the %s tier's %d.%s", cpu, tier, l.MaxCPU, raise(tier))
		}
		return fmt.Errorf("cpu must be one of %v units on the %s tier", sortedCPUs(tier), tier)
	}
	valid := false
	for _, m := range sizes {
		if m == memoryMB {
			valid = true
		}
	}
	if !valid {
		msg := fmt.Sprintf("memory for %d CPU units must be one of %v MiB on the %s tier", cpu, sizes, tier)
		if memoryMB > l.MaxMemoryMB {
			return errors.New(msg + "." + raise(tier))
		}
		return errors.New(msg)
	}
	if replicas < 0 {
		return errors.New("replicas cannot be negative")
	}
	if replicas > l.MaxReplicas {
		return fmt.Errorf("the %s tier runs up to %d replicas.%s", tier, l.MaxReplicas, raise(tier))
	}
	return nil
}

// sortedCPUs is the CPU sizes a tier allows, smallest first.
func sortedCPUs(tier AppTier) []int {
	sizes := SizesFor(tier)
	out := make([]int, 0, len(sizes))
	for cpu := range sizes {
		out = append(out, cpu)
	}
	sort.Ints(out)
	return out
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

// ReserveName makes name unusable as an app name (the control plane's own
// hostname label, for one). Called once at boot with the platform slug.
func ReserveName(name string) { reservedNames[name] = true }
