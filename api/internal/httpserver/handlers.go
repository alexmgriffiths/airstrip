package httpserver

import (
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/awsx"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/features"
	"airstrip/api/internal/scan"
	"airstrip/api/internal/stacktemplate"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

// --- JSON shapes (mirror docs/API.md) ----------------------------------------

type deploymentJSON struct {
	ID            string `json:"id"`
	AppID         string `json:"appId"`
	Number        int    `json:"number"`
	CommitSHA     string `json:"commitSha"`
	CommitMessage string `json:"commitMessage"`
	Trigger       string `json:"trigger"`
	TriggeredBy   string `json:"triggeredBy"`
	Status        string `json:"status"`
	BuildStatus   string `json:"buildStatus"`
	RolloutStatus string `json:"rolloutStatus"`
	ImageURI      string `json:"imageUri"`
	ScanPassed    *bool  `json:"scanPassed"`
	// ScanFindings is what the security scan reported, each with plain-words
	// advice; ScanSummary is the one-line explanation. Empty for a clean scan.
	ScanFindings []scanFindingJSON `json:"scanFindings"`
	ScanSummary  string            `json:"scanSummary"`
	// ScanBlocked names the class of finding the security scan stopped this
	// deployment on: "vulnerabilities", "secrets", or "" when it did not
	// stop it. A workspace admin can override exactly that one.
	ScanBlocked string     `json:"scanBlocked"`
	StackEvent  string     `json:"stackEvent"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	// Artifact is where a static or serverless build's files are ("" for a
	// container, whose imageUri is the artifact); Note is one line about the
	// deployment: what the build produced, or that it moved the app to a
	// container and why.
	Artifact string `json:"artifact"`
	Note     string `json:"note"`
}

type scanFindingJSON struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Package   string `json:"package"`
	Path      string `json:"path"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Line      int    `json:"line"`
	Advice    string `json:"advice"`
}

func (s *Server) toDeployment(d domain.Deployment) deploymentJSON {
	findings := make([]scanFindingJSON, 0, len(d.ScanFindings))
	for _, f := range d.ScanFindings {
		findings = append(findings, scanFindingJSON{
			Kind: f.Kind, ID: f.ID, Package: f.Package, Path: f.Path, Installed: f.Installed, Fixed: f.Fixed,
			Severity: f.Severity, Title: f.Title, URL: f.URL, Line: f.Line, Advice: scan.Advice(f),
		})
	}
	blocked := domain.ScanClasses(string(d.ScanBlocked))
	if len(blocked) == 0 && d.BuildStatus == domain.PhaseFailed && d.ScanPassed != nil && !*d.ScanPassed {
		// A deployment from before per-workspace policies: the scan stopped
		// it, and everything it found is why.
		blocked = scan.BlockedClasses(d.ScanFindings, &scan.Verdict{Blocked: 1})
	}
	return deploymentJSON{
		ID: d.ID, AppID: d.AppID, Number: d.Number, CommitSHA: d.CommitSHA, CommitMessage: d.CommitMessage,
		Trigger: string(d.Trigger), TriggeredBy: d.TriggeredBy, Status: string(d.Status()),
		BuildStatus: string(d.BuildStatus), RolloutStatus: string(d.RolloutStatus), ImageURI: d.ImageURI,
		ScanPassed: d.ScanPassed, ScanFindings: findings, ScanSummary: scan.Summary(d.ScanFindings, blocked),
		ScanBlocked: string(d.ScanBlocked), StackEvent: d.StackEvent, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt,
		Artifact: d.Artifact, Note: d.Output,
	}
}

// tierLimitsJSON is the ceiling table for one app tier, so the UI can show
// what an app may be sized to and what raising it would take. Everything
// here scales with the tier: nothing is raised by asking the operator.
type tierLimitsJSON struct {
	Tier        string `json:"tier"`
	MaxCPU      int    `json:"maxCpu"`
	MaxMemoryMB int    `json:"maxMemoryMb"`
	MaxReplicas int    `json:"maxReplicas"`
	MaxJobs     int    `json:"maxJobs"`
	// CPUSizes is the memory sizes each CPU size may be paired with, keyed
	// by CPU units, so the sizing control only offers what is accepted.
	CPUSizes map[string][]int `json:"cpuSizes"`
	Database dbCapsJSON       `json:"database"`
	// NextTier is the tier that allows more, or "" at the largest one.
	NextTier string `json:"nextTier"`
}

type dbCapsJSON struct {
	Connections int `json:"connections"`
	StorageGB   int `json:"storageGb"`
}

func toTierLimits(t domain.AppTier) tierLimitsJSON {
	l := domain.LimitsFor(t)
	sizes := map[string][]int{}
	for cpu, mems := range domain.SizesFor(t) {
		sort.Ints(mems)
		sizes[strconv.Itoa(cpu)] = mems
	}
	return tierLimitsJSON{
		Tier: string(t), MaxCPU: l.MaxCPU, MaxMemoryMB: l.MaxMemoryMB, MaxReplicas: l.MaxReplicas, MaxJobs: l.MaxJobs,
		CPUSizes: sizes, Database: dbCapsJSON{Connections: l.DBConnections, StorageGB: l.DBStorageGB},
		NextTier: string(domain.NextTier(t)),
	}
}

// tierTable is every tier's ceilings, for /api/v1/meta.
func tierTable() map[string]tierLimitsJSON {
	out := map[string]tierLimitsJSON{}
	for _, t := range domain.Tiers {
		out[string(t)] = toTierLimits(t)
	}
	return out
}

type appJSON struct {
	ID               string          `json:"id"`
	WorkspaceID      string          `json:"workspaceId"`
	Name             string          `json:"name"`
	Slug             string          `json:"slug"`
	URL              string          `json:"url"`
	OwnerID          string          `json:"ownerId"`
	OwnerEmail       string          `json:"ownerEmail"`
	RepoID           int64           `json:"repoId"`
	RepoFullName     string          `json:"repoFullName"`
	DefaultBranch    string          `json:"defaultBranch"`
	RootDir          string          `json:"rootDir"`
	Framework        string          `json:"framework"`
	Builder          string          `json:"builder"`
	BuildCommand     string          `json:"buildCommand"`
	StartCommand     string          `json:"startCommand"`
	OutputDir        string          `json:"outputDir"`
	Port             int             `json:"port"`
	HealthPath       string          `json:"healthPath"`
	CPU              int             `json:"cpu"`
	MemoryMB         int             `json:"memoryMb"`
	Replicas         int             `json:"replicas"`
	HasDatabase      bool            `json:"hasDatabase"`
	HasCache         bool            `json:"hasCache"`
	RequireAuth      bool            `json:"requireAuth"`
	HasStorage       bool            `json:"hasStorage"`
	StorageRetention int             `json:"storageRetentionDays"`
	StorageBucket    string          `json:"storageBucket,omitempty"`
	Notify           bool            `json:"notify"`
	Status           string          `json:"status"`
	CreatedAt        time.Time       `json:"createdAt"`
	UpdatedAt        time.Time       `json:"updatedAt"`
	LatestDeployment *deploymentJSON `json:"latestDeployment"`
	Kind             string          `json:"kind"`
	Job              *jobJSON        `json:"job,omitempty"`
	Tier             string          `json:"tier"`
	ManagedByConfig  []string        `json:"managedByConfig"`
	HasIcon          bool            `json:"hasIcon"`
	Warning          string          `json:"warning,omitempty"`
	Database         *databaseJSON   `json:"database,omitempty"`
	// Limits is what this app's tier allows, so the UI can show the ceiling
	// next to the setting and name the tier that raises it.
	Limits tierLimitsJSON `json:"limits"`
	// How the app runs (docs/adr/0001) and what its repository fits.
	Runtime         string                 `json:"runtime"`
	RuntimeLabel    string                 `json:"runtimeLabel"`
	DetectedRuntime string                 `json:"detectedRuntime"`
	RuntimeReason   string                 `json:"runtimeReason"`
	RuntimeNotice   string                 `json:"runtimeNotice"`
	RuntimeNoticeAt *time.Time             `json:"runtimeNoticeAt"`
	StaticMode      string                 `json:"staticMode"`
	Runtimes        []deploy.RuntimeChoice `json:"runtimes"`
}

func (s *Server) toApp(r *http.Request, a domain.App) appJSON {
	j := appJSON{
		ID: a.ID, WorkspaceID: a.WorkspaceID, Name: a.Name, Slug: a.Slug, URL: s.deploy.AppURL(a), OwnerID: a.OwnerID, OwnerEmail: a.OwnerEmail,
		RepoID: a.RepoID, RepoFullName: a.RepoFullName, DefaultBranch: a.DefaultBranch, RootDir: a.RootDir,
		Framework: a.Framework, Builder: string(a.Builder), BuildCommand: a.BuildCommand, StartCommand: a.StartCommand,
		OutputDir: a.OutputDir, Port: a.Port, HealthPath: a.HealthPath, CPU: a.CPU, MemoryMB: a.MemoryMB,
		Replicas: a.Replicas, HasDatabase: a.HasDatabase, HasCache: a.HasCache, RequireAuth: a.RequireAuth, HasStorage: a.HasStorage, StorageRetention: a.StorageRetentionDays, Notify: a.Notify, Status: string(a.Status), CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
	j.Kind = string(a.Kind)
	j.ManagedByConfig = a.ConfigManaged
	j.HasIcon = a.IconType != ""
	if j.ManagedByConfig == nil {
		j.ManagedByConfig = []string{}
	}
	if j.Kind == "" {
		j.Kind = string(domain.AppKindWeb)
	}
	j.Tier = string(a.Tier)
	if j.Tier == "" {
		j.Tier = string(domain.TierStandard)
	}
	j.Limits = toTierLimits(domain.AppTier(j.Tier))
	j.Runtime = string(a.Runtime.OrDefault())
	j.RuntimeLabel = a.Runtime.Label()
	j.DetectedRuntime = string(a.DetectedRuntime)
	j.RuntimeReason = a.RuntimeReason
	j.RuntimeNotice = a.RuntimeNotice
	j.RuntimeNoticeAt = a.RuntimeNoticeAt
	j.StaticMode = a.StaticMode
	j.Runtimes = s.deploy.RuntimeChoices(a.Framework, a.Builder, a.Kind, a.HasCache)
	if a.Job != nil {
		j.Job = &jobJSON{Name: domain.JobAppRunName, Schedule: a.Job.Schedule, ScheduleExpression: a.Job.ScheduleExpr, ScheduleText: a.Job.ScheduleText, Command: a.StartCommand, TimeoutMinutes: a.Job.TimeoutMinutes, Enabled: a.Job.Enabled}
	}
	if a.HasStorage {
		j.StorageBucket = stacktemplate.BucketName(s.cfg.PlatformName, a.Slug, s.cfg.AWSAccountID)
	}
	if a.HasDatabase {
		j.Database = s.toDatabase(a)
	}
	if d, err := s.store.LatestDeployment(r.Context(), a.ID); err == nil {
		dj := s.toDeployment(d)
		j.LatestDeployment = &dj
	}
	return j
}

type logLinesJSON struct {
	Lines     []logLineJSON `json:"lines"`
	NextSince *string       `json:"nextSince"`
}

type logLineJSON struct {
	TS      string `json:"ts"`
	Message string `json:"message"`
}

func toLogLines(lines []awsx.LogLine) logLinesJSON {
	out := logLinesJSON{Lines: make([]logLineJSON, 0, len(lines))}
	for _, l := range lines {
		out.Lines = append(out.Lines, logLineJSON{TS: l.Time.UTC().Format(time.RFC3339Nano), Message: l.Message})
	}
	if n := len(lines); n > 0 {
		s := lines[n-1].Time.UTC().Format(time.RFC3339Nano)
		out.NextSince = &s
	}
	return out
}

type auditJSON struct {
	ID          int64          `json:"id"`
	At          time.Time      `json:"at"`
	WorkspaceID string         `json:"workspaceId"`
	ActorEmail  string         `json:"actorEmail"`
	Action      string         `json:"action"`
	AppName     *string        `json:"appName"`
	Detail      map[string]any `json:"detail"`
}

func toAudit(evs []domain.AuditEvent) []auditJSON {
	out := make([]auditJSON, 0, len(evs))
	for _, ev := range evs {
		j := auditJSON{ID: ev.ID, At: ev.At, WorkspaceID: ev.WorkspaceID, ActorEmail: ev.ActorEmail, Action: ev.Action, Detail: ev.Detail}
		if ev.AppName != "" {
			n := ev.AppName
			j.AppName = &n
		}
		out = append(out, j)
	}
	return out
}

// --- meta --------------------------------------------------------------------

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	installURL, appSlug := "", ""
	if s.gh.Configured() {
		appSlug = s.gh.AppSlug(r.Context())
		installURL = s.gh.AppURL(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"platform":            s.cfg.PlatformName,
		"productName":         s.cfg.ProductName,
		"stage":               s.cfg.Stage,
		"baseDomain":          s.cfg.BaseDomain,
		"githubAppConfigured": s.gh.Configured(),
		"githubAppSlug":       appSlug,
		"githubInstallUrl":    installURL,
		"signInConfigured":    s.github.Configured(),
		"authGating":          s.deploy.AuthGatingAvailable(),
		"authRedirectUri":     s.deploy.AuthBrokerRedirectURI(),
		// What each tier allows: the UI shows the ceilings, and a customer
		// at one raises it by moving the app up a tier.
		"limits":   tierTable(),
		"features": features.Snapshot(r.Context(), features.Context{}),
		// The edge (docs/adr/0001) exists: static and serverless runtimes can be chosen.
		"edge": s.cfg.EdgeConfigured(),
	})
}

// queryInt reads an integer query parameter, 0 when absent or malformed.
func queryInt(r *http.Request, key string) int {
	n, _ := strconv.Atoi(r.URL.Query().Get(key))
	return n
}

// --- repos -------------------------------------------------------------------

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	repos, err := s.deploy.Repos(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	apps, err := s.store.ListApps(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	used := map[int64]string{}
	for _, a := range apps {
		used[a.RepoID] = a.Name
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].PushedAt.After(repos[j].PushedAt) })
	type repoJSON struct {
		ID            int64     `json:"id"`
		FullName      string    `json:"fullName"`
		Name          string    `json:"name"`
		Private       bool      `json:"private"`
		DefaultBranch string    `json:"defaultBranch"`
		PushedAt      time.Time `json:"pushedAt"`
		AppName       *string   `json:"appName"`
		// InstallationID is the workspace's installation the repository is reached through.
		InstallationID int64 `json:"installationId"`
	}
	out := make([]repoJSON, 0, len(repos))
	for _, rp := range repos {
		j := repoJSON{ID: rp.ID, FullName: rp.FullName, Name: rp.Name, Private: rp.Private, DefaultBranch: rp.DefaultBranch, PushedAt: rp.PushedAt, InstallationID: rp.InstallationID}
		if n, ok := used[rp.ID]; ok {
			j.AppName = &n
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request) {
	repoID, err := strconv.ParseInt(r.PathValue("repoId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad repo id")
		return
	}
	u, _ := auth.UserFrom(r.Context())
	rootDir := strings.Trim(r.URL.Query().Get("rootDir"), "/")
	plan, cfg, head, _, err := s.deploy.Plan(r.Context(), u.WorkspaceID, repoID, rootDir)
	if err != nil {
		s.fail(w, err)
		return
	}
	kind := domain.AppKindWeb
	if cfg != nil && cfg.Kind != nil && *cfg.Kind == string(domain.AppKindJob) {
		kind = domain.AppKindJob
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":        cfg,
		"framework":     plan.Framework,
		"builder":       plan.Builder,
		"buildCommand":  plan.BuildCommand,
		"startCommand":  plan.StartCommand,
		"outputDir":     plan.OutputDir,
		"port":          plan.Port,
		"notes":         plan.Notes,
		"headSha":       head.SHA,
		"headMessage":   head.Message,
		"runtime":       plan.Runtime.OrDefault(),
		"runtimeReason": plan.RuntimeReason,
		"staticMode":    plan.StaticMode,
		"adapter":       plan.Adapter,
		"runtimes":      s.deploy.RuntimeChoices(string(plan.Framework), domain.Builder(plan.Builder), kind, cfg != nil && cfg.Redis != nil && *cfg.Redis),
	})
}

// --- apps --------------------------------------------------------------------

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	apps, err := s.store.ListApps(r.Context(), u.WorkspaceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]appJSON, 0, len(apps))
	for _, a := range apps {
		out = append(out, s.toApp(r, a))
	}
	writeJSON(w, http.StatusOK, out)
}

type createAppBody struct {
	Name         string `json:"name"`
	RepoID       int64  `json:"repoId"`
	RootDir      string `json:"rootDir"`
	Builder      string `json:"builder"`
	Framework    string `json:"framework"`
	BuildCommand string `json:"buildCommand"`
	StartCommand string `json:"startCommand"`
	OutputDir    string `json:"outputDir"`
	Port         int    `json:"port"`
	HealthPath   string `json:"healthPath"`
	CPU          int    `json:"cpu"`
	MemoryMB     int    `json:"memoryMb"`
	Replicas     int    `json:"replicas"`
	WantDatabase bool   `json:"wantDatabase"`
	// RequireAuth omitted means on (when sign-in gating is available).
	// Explicitly false asks for a public app, which only an admin can do.
	RequireAuth *bool `json:"requireAuth"`
	// Kind "job": the start command runs on Schedule and exits; no address.
	Kind           string `json:"kind"`
	Schedule       string `json:"schedule"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
	// Tier "standard" (default, Fargate Spot) or "reliable" (on-demand Fargate).
	Tier string `json:"tier"`
	// Add-ons and jobs at creation, usually from the repo's settings file.
	WantCache            bool      `json:"wantCache"`
	WantStorage          bool      `json:"wantStorage"`
	StorageRetentionDays int       `json:"storageRetentionDays"`
	Jobs                 []jobBody `json:"jobs"`
	// Runtime "static" | "serverless" | "container" (default). StaticMode
	// "spa" | "pages" goes with static. DetectedRuntime and RuntimeReason
	// are what the plan said, kept on the app.
	Runtime         string `json:"runtime"`
	StaticMode      string `json:"staticMode"`
	DetectedRuntime string `json:"detectedRuntime"`
	RuntimeReason   string `json:"runtimeReason"`
}

func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var b createAppBody
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	app, err := s.deploy.CreateApp(r.Context(), u, deploy.CreateAppInput{
		Name: strings.TrimSpace(b.Name), RepoID: b.RepoID, RootDir: b.RootDir, Builder: domain.Builder(b.Builder),
		Framework: b.Framework, BuildCommand: b.BuildCommand, StartCommand: b.StartCommand, OutputDir: b.OutputDir,
		Port: b.Port, HealthPath: b.HealthPath, CPU: b.CPU, MemoryMB: b.MemoryMB, Replicas: b.Replicas, WantDatabase: b.WantDatabase, RequireAuth: b.RequireAuth,
		Kind: domain.AppKind(b.Kind), Schedule: b.Schedule, TimeoutMinutes: b.TimeoutMinutes, Tier: domain.AppTier(b.Tier),
		WantCache: b.WantCache, WantStorage: b.WantStorage, StorageRetentionDays: b.StorageRetentionDays, Jobs: jobInputs(b.Jobs),
		Runtime: domain.Runtime(b.Runtime), StaticMode: b.StaticMode, DetectedRuntime: domain.Runtime(b.DetectedRuntime), RuntimeReason: b.RuntimeReason,
	})
	if err != nil {
		if app.ID != "" {
			// Created but a follow-up step failed; return the app with the
			// warning attached so the UI can land on it and show the problem.
			j := s.toApp(r, app)
			j.Warning = err.Error()
			writeJSON(w, http.StatusCreated, j)
			return
		}
		s.failValidation(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.toApp(r, app))
}

// failValidation treats unknown errors from create/update as user errors,
// since almost all of them are: bad name, bad sizing, unreachable repo.
func (s *Server) failValidation(w http.ResponseWriter, err error) {
	var blocked *deploy.BillingBlocked
	switch {
	case errors.As(err, &blocked):
		s.fail(w, err)
	case errors.Is(err, store.ErrConflict), errors.Is(err, deploy.ErrGitHubMissing), errors.Is(err, deploy.ErrAWSUnavailable),
		errors.Is(err, deploy.ErrNoInstallation), errors.Is(err, deploy.ErrAuthUnavailable), errors.Is(err, deploy.ErrPublicNeedsAdmin),
		errors.Is(err, deploy.ErrEdgeUnavailable), errors.Is(err, deploy.ErrNoServer), errors.Is(err, deploy.ErrRedisNeedsContainer):
		s.fail(w, err)
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

// withApp loads the app named {name} in the caller's workspace. Membership
// of the workspace is the whole check: every member can see and manage its
// apps; an app in another workspace does not exist as far as the caller is
// concerned.
func (s *Server) withApp(h func(w http.ResponseWriter, r *http.Request, app domain.App)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		app, err := s.store.GetAppByName(r.Context(), u.WorkspaceID, r.PathValue("name"))
		if err != nil {
			s.fail(w, err)
			return
		}
		telemetry.SetAttributes(r.Context(), attribute.String("app.slug", app.Slug))
		h(w, r, app)
	})
}

func (s *Server) handleGetApp(w http.ResponseWriter, r *http.Request, app domain.App) {
	writeJSON(w, http.StatusOK, s.toApp(r, app))
}

type updateAppBody struct {
	RootDir      *string `json:"rootDir"`
	Builder      *string `json:"builder"`
	BuildCommand *string `json:"buildCommand"`
	StartCommand *string `json:"startCommand"`
	OutputDir    *string `json:"outputDir"`
	Port         *int    `json:"port"`
	HealthPath   *string `json:"healthPath"`
	CPU          *int    `json:"cpu"`
	MemoryMB     *int    `json:"memoryMb"`
	Replicas     *int    `json:"replicas"`
	RequireAuth  *bool   `json:"requireAuth"`
	Tier         *string `json:"tier"`
	Runtime      *string `json:"runtime"`
	StaticMode   *string `json:"staticMode"`
}

func (s *Server) handleUpdateApp(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b updateAppBody
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in := deploy.UpdateAppInput{
		RootDir: b.RootDir, BuildCommand: b.BuildCommand, StartCommand: b.StartCommand, OutputDir: b.OutputDir,
		Port: b.Port, HealthPath: b.HealthPath, CPU: b.CPU, MemoryMB: b.MemoryMB, Replicas: b.Replicas, RequireAuth: b.RequireAuth,
	}
	if b.Builder != nil {
		bd := domain.Builder(*b.Builder)
		in.Builder = &bd
	}
	if b.Tier != nil {
		t := domain.AppTier(*b.Tier)
		if !t.Valid() {
			writeError(w, http.StatusBadRequest, "tier must be standard or reliable")
			return
		}
		in.Tier = &t
	}
	if b.Runtime != nil {
		rt := domain.Runtime(*b.Runtime)
		if !rt.Valid() {
			writeError(w, http.StatusBadRequest, "runtime must be static, serverless or container")
			return
		}
		in.Runtime = &rt
		in.StaticMode = b.StaticMode
	}
	updated, err := s.deploy.UpdateApp(r.Context(), u, app, in)
	if err != nil {
		s.failValidation(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

// handleDismissRuntimeNotice clears the banner about a deployment that
// moved the app to a container.
func (s *Server) handleDismissRuntimeNotice(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.deploy.DismissRuntimeNotice(r.Context(), u, app); err != nil {
		s.fail(w, err)
		return
	}
	updated, err := s.store.GetAppByID(r.Context(), app.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

func (s *Server) handleDeleteApp(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.deploy.DeleteApp(r.Context(), u, app); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// --- deployments -------------------------------------------------------------

func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	d, err := s.deploy.DeployHead(r.Context(), u, app)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.toDeployment(d))
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request, app domain.App) {
	deps, err := s.store.ListDeployments(r.Context(), app.ID, 50)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]deploymentJSON, 0, len(deps))
	for _, d := range deps {
		out = append(out, s.toDeployment(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deploymentFrom(r *http.Request, app domain.App) (domain.Deployment, error) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return domain.Deployment{}, store.ErrNotFound
	}
	return s.store.GetDeployment(r.Context(), app.ID, n)
}

func (s *Server) handleGetDeployment(w http.ResponseWriter, r *http.Request, app domain.App) {
	d, err := s.deploymentFrom(r, app)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toDeployment(d))
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	target, err := s.deploymentFrom(r, app)
	if err != nil {
		s.fail(w, err)
		return
	}
	d, err := s.deploy.Rollback(r.Context(), u, app, target)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.toDeployment(d))
}

// handleOverrideScan deploys a commit the security scan stopped, with the
// class that stopped it demoted to a warning for that one build. Workspace
// admins and owners only.
func (s *Server) handleOverrideScan(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	target, err := s.deploymentFrom(r, app)
	if err != nil {
		s.fail(w, err)
		return
	}
	d, err := s.deploy.OverrideScan(r.Context(), u, app, target)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.toDeployment(d))
}

func (s *Server) handleCancelDeployment(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	target, err := s.deploymentFrom(r, app)
	if err != nil {
		s.fail(w, err)
		return
	}
	d, err := s.deploy.Cancel(r.Context(), u, app, target)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.toDeployment(d))
}

func (s *Server) handleBuildLogs(w http.ResponseWriter, r *http.Request, app domain.App) {
	d, err := s.deploymentFrom(r, app)
	if err != nil {
		s.fail(w, err)
		return
	}
	lines, err := s.deploy.BuildLogs(r.Context(), d)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toLogLines(lines))
}

var taskIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Server) handleRuntimeLogs(w http.ResponseWriter, r *http.Request, app domain.App) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if task := q.Get("task"); task != "" {
		// One task's output (a job run), no paging.
		if !taskIDRe.MatchString(task) {
			writeError(w, http.StatusBadRequest, "that is not a task id")
			return
		}
		lines, err := s.deploy.TaskLogs(r.Context(), app, task, limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toLogLines(lines))
		return
	}
	var since time.Time
	if v := q.Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			since = t
		}
	}
	lines, err := s.deploy.RuntimeLogs(r.Context(), app, since, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := toLogLines(lines)
	if out.NextSince == nil && !since.IsZero() {
		v := since.UTC().Format(time.RFC3339Nano)
		out.NextSince = &v
	}
	writeJSON(w, http.StatusOK, out)
}

// --- env ---------------------------------------------------------------------

type envJSON struct {
	Key       string    `json:"key"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (s *Server) writeEnv(w http.ResponseWriter, r *http.Request, app domain.App) {
	vars, err := s.store.ListEnvVars(r.Context(), app.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]envJSON, 0, len(vars))
	for _, v := range vars {
		out = append(out, envJSON{Key: v.Key, UpdatedBy: v.UpdatedBy, UpdatedAt: v.UpdatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListEnv(w http.ResponseWriter, r *http.Request, app domain.App) {
	s.writeEnv(w, r, app)
}

func (s *Server) handleSetEnv(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		Vars map[string]string `json:"vars"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(b.Vars) == 0 {
		writeError(w, http.StatusBadRequest, "no variables given")
		return
	}
	if len(b.Vars) > 100 {
		writeError(w, http.StatusBadRequest, "too many variables in one request")
		return
	}
	if err := s.deploy.SetEnv(r.Context(), u, app, b.Vars); err != nil {
		s.failValidation(w, err)
		return
	}
	s.writeEnv(w, r, app)
}

func (s *Server) handleDeleteEnv(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.deploy.DeleteEnv(r.Context(), u, app, r.PathValue("key")); err != nil {
		s.failValidation(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- database ----------------------------------------------------------------

func (s *Server) handleProvisionDatabase(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	if _, err := s.deploy.ProvisionDatabase(r.Context(), u, app); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"provisioned": true})
}

func (s *Server) handleEnableStorage(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		RetentionDays int `json:"retentionDays"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.deploy.SetStorage(r.Context(), u, app, true, b.RetentionDays)
	if err != nil {
		s.failValidation(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

func (s *Server) handleDisableStorage(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	updated, err := s.deploy.SetStorage(r.Context(), u, app, false, 0)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

func (s *Server) handleEnableCache(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	updated, err := s.deploy.SetCache(r.Context(), u, app, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

func (s *Server) handleDisableCache(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	updated, err := s.deploy.SetCache(r.Context(), u, app, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toApp(r, updated))
}

// --- audit -------------------------------------------------------------------

func (s *Server) handleAppAudit(w http.ResponseWriter, r *http.Request, app domain.App) {
	evs, err := s.store.ListAudit(r.Context(), app.WorkspaceID, app.ID, 200)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAudit(evs))
}

func jobInputs(bodies []jobBody) []deploy.JobInput {
	out := make([]deploy.JobInput, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, b.input())
	}
	return out
}

// handleIcon serves the repo favicon stored at the last build. Same-origin,
// behind the session like everything else, cached briefly by the browser.
func (s *Server) handleIcon(w http.ResponseWriter, r *http.Request, app domain.App) {
	data, ctype, err := s.store.GetAppIcon(r.Context(), app.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}
