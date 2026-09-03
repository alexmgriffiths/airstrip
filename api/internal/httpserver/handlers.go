package httpserver

import (
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"runway/api/internal/auth"
	"runway/api/internal/awsx"
	"runway/api/internal/deploy"
	"runway/api/internal/domain"
	"runway/api/internal/scan"
	"runway/api/internal/stacktemplate"
	"runway/api/internal/store"
)

// --- JSON shapes (mirror docs/API.md) ----------------------------------------

type userJSON struct {
	ID        string     `json:"id"`
	Email     string     `json:"email"`
	Name      string     `json:"name"`
	Role      string     `json:"role"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	LastSeen  *time.Time `json:"lastSeen,omitempty"`
}

func toUser(u domain.User, full bool) userJSON {
	j := userJSON{ID: u.ID, Email: u.Email, Name: u.Name, Role: string(u.Role)}
	if full {
		j.CreatedAt, j.LastSeen = &u.CreatedAt, &u.LastSeen
	}
	return j
}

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
	StackEvent   string            `json:"stackEvent"`
	StartedAt    time.Time         `json:"startedAt"`
	FinishedAt   *time.Time        `json:"finishedAt"`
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
	Allowed   bool   `json:"allowed"`
	Advice    string `json:"advice"`
}

func toDeployment(d domain.Deployment) deploymentJSON {
	findings := make([]scanFindingJSON, 0, len(d.ScanFindings))
	for _, f := range d.ScanFindings {
		findings = append(findings, scanFindingJSON{
			Kind: f.Kind, ID: f.ID, Package: f.Package, Path: f.Path, Installed: f.Installed, Fixed: f.Fixed,
			Severity: f.Severity, Title: f.Title, URL: f.URL, Line: f.Line, Allowed: f.Allowed, Advice: scan.Advice(f),
		})
	}
	blocked := d.BuildStatus == domain.PhaseFailed && d.ScanPassed != nil && !*d.ScanPassed
	return deploymentJSON{
		ID: d.ID, AppID: d.AppID, Number: d.Number, CommitSHA: d.CommitSHA, CommitMessage: d.CommitMessage,
		Trigger: string(d.Trigger), TriggeredBy: d.TriggeredBy, Status: string(d.Status()),
		BuildStatus: string(d.BuildStatus), RolloutStatus: string(d.RolloutStatus), ImageURI: d.ImageURI,
		ScanPassed: d.ScanPassed, ScanFindings: findings, ScanSummary: scan.Summary(d.ScanFindings, blocked),
		StackEvent: d.StackEvent, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt,
	}
}

type appJSON struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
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
	ManagedByConfig  []string        `json:"managedByConfig"`
	HasIcon          bool            `json:"hasIcon"`
	Warning          string          `json:"warning,omitempty"`
}

func (s *Server) toApp(r *http.Request, a domain.App) appJSON {
	j := appJSON{
		ID: a.ID, Name: a.Name, URL: s.deploy.AppURL(a), OwnerID: a.OwnerID, OwnerEmail: a.OwnerEmail,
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
	if a.Job != nil {
		j.Job = &jobJSON{Name: domain.JobAppRunName, Schedule: a.Job.Schedule, ScheduleExpression: a.Job.ScheduleExpr, ScheduleText: a.Job.ScheduleText, Command: a.StartCommand, TimeoutMinutes: a.Job.TimeoutMinutes, Enabled: a.Job.Enabled}
	}
	if a.HasStorage {
		j.StorageBucket = stacktemplate.BucketName(s.cfg.PlatformName, a.Name, s.cfg.AWSAccountID)
	}
	if d, err := s.store.LatestDeployment(r.Context(), a.ID); err == nil {
		dj := toDeployment(d)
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
	ID         int64          `json:"id"`
	At         time.Time      `json:"at"`
	ActorEmail string         `json:"actorEmail"`
	Action     string         `json:"action"`
	AppName    *string        `json:"appName"`
	Detail     map[string]any `json:"detail"`
}

func toAudit(evs []domain.AuditEvent) []auditJSON {
	out := make([]auditJSON, 0, len(evs))
	for _, ev := range evs {
		j := auditJSON{ID: ev.ID, At: ev.At, ActorEmail: ev.ActorEmail, Action: ev.Action, Detail: ev.Detail}
		if ev.AppName != "" {
			n := ev.AppName
			j.AppName = &n
		}
		out = append(out, j)
	}
	return out
}

// --- meta & me ---------------------------------------------------------------

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	installURL := ""
	if s.gh.Configured() {
		installURL = s.gh.InstallURL(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"platform":            s.cfg.PlatformName,
		"stage":               s.cfg.Stage,
		"baseDomain":          s.cfg.BaseDomain,
		"githubOrg":           s.cfg.GitHubOrg,
		"githubAppConfigured": s.gh.Configured(),
		"githubInstallUrl":    installURL,
		"authGating":          s.deploy.AuthGatingAvailable(),
		"authRedirectUri":     s.deploy.AuthBrokerRedirectURI(),
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	writeJSON(w, http.StatusOK, toUser(u, false))
}

// --- repos -------------------------------------------------------------------

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := s.deploy.Repos(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	apps, err := s.store.ListApps(r.Context(), "")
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
		Allowed       bool      `json:"allowed"`
	}
	out := make([]repoJSON, 0, len(repos))
	for _, rp := range repos {
		j := repoJSON{ID: rp.ID, FullName: rp.FullName, Name: rp.Name, Private: rp.Private, DefaultBranch: rp.DefaultBranch, PushedAt: rp.PushedAt, Allowed: rp.Allowed}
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
	rootDir := strings.Trim(r.URL.Query().Get("rootDir"), "/")
	plan, cfg, head, _, err := s.deploy.Plan(r.Context(), repoID, rootDir)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":       cfg,
		"framework":    plan.Framework,
		"builder":      plan.Builder,
		"buildCommand": plan.BuildCommand,
		"startCommand": plan.StartCommand,
		"outputDir":    plan.OutputDir,
		"port":         plan.Port,
		"notes":        plan.Notes,
		"headSha":      head.SHA,
		"headMessage":  head.Message,
	})
}

// --- apps --------------------------------------------------------------------

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	owner := u.ID
	if u.IsAdmin() {
		owner = ""
	}
	apps, err := s.store.ListApps(r.Context(), owner)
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
	// Add-ons and jobs at creation, usually from the repo's runway.json.
	WantCache            bool      `json:"wantCache"`
	WantStorage          bool      `json:"wantStorage"`
	StorageRetentionDays int       `json:"storageRetentionDays"`
	Jobs                 []jobBody `json:"jobs"`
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
		Kind: domain.AppKind(b.Kind), Schedule: b.Schedule, TimeoutMinutes: b.TimeoutMinutes,
		WantCache: b.WantCache, WantStorage: b.WantStorage, StorageRetentionDays: b.StorageRetentionDays, Jobs: jobInputs(b.Jobs),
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
	switch {
	case errors.Is(err, store.ErrConflict), errors.Is(err, deploy.ErrGitHubMissing), errors.Is(err, deploy.ErrAWSUnavailable),
		errors.Is(err, deploy.ErrRepoNotAllowed), errors.Is(err, deploy.ErrAuthUnavailable), errors.Is(err, deploy.ErrPublicNeedsAdmin):
		s.fail(w, err)
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

// withApp loads the app from {name} and enforces ownership.
func (s *Server) withApp(h func(w http.ResponseWriter, r *http.Request, app domain.App)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		app, err := s.store.GetAppByName(r.Context(), r.PathValue("name"))
		if err != nil {
			s.fail(w, err)
			return
		}
		if app.OwnerID != u.ID && !u.IsAdmin() {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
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
	updated, err := s.deploy.UpdateApp(r.Context(), u, app, in)
	if err != nil {
		s.failValidation(w, err)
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
	writeJSON(w, http.StatusAccepted, toDeployment(d))
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request, app domain.App) {
	deps, err := s.store.ListDeployments(r.Context(), app.ID, 50)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]deploymentJSON, 0, len(deps))
	for _, d := range deps {
		out = append(out, toDeployment(d))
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
	writeJSON(w, http.StatusOK, toDeployment(d))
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
	writeJSON(w, http.StatusAccepted, toDeployment(d))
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
	writeJSON(w, http.StatusAccepted, toDeployment(d))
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
	evs, err := s.store.ListAudit(r.Context(), app.ID, 200)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAudit(evs))
}

// --- admin -------------------------------------------------------------------

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]userJSON, 0, len(users))
	for _, u := range users {
		out = append(out, toUser(u, true))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminSetRole(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	var b struct {
		Role string `json:"role"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	role := domain.Role(b.Role)
	if role != domain.RoleAdmin && role != domain.RoleMember {
		writeError(w, http.StatusBadRequest, "role must be member or admin")
		return
	}
	id := r.PathValue("id")
	if id == actor.ID && role != domain.RoleAdmin {
		writeError(w, http.StatusBadRequest, "you cannot remove your own admin role")
		return
	}
	if err := s.store.SetUserRole(r.Context(), id, role); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: "user.role", Detail: map[string]any{"user": id, "role": role}})
	u, err := s.store.GetUser(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toUser(u, true))
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	evs, err := s.store.ListAudit(r.Context(), "", limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAudit(evs))
}

// --- admin: repository allowlist ---------------------------------------------

type allowRuleJSON struct {
	Pattern string    `json:"pattern"`
	Note    string    `json:"note"`
	AddedBy string    `json:"addedBy"`
	AddedAt time.Time `json:"addedAt"`
}

func (s *Server) writeAllowlist(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListAllowlist(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]allowRuleJSON, 0, len(rules))
	for _, ru := range rules {
		out = append(out, allowRuleJSON{Pattern: ru.Pattern, Note: ru.Note, AddedBy: ru.AddedBy, AddedAt: ru.AddedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminAllowlist(w http.ResponseWriter, r *http.Request) {
	s.writeAllowlist(w, r)
}

func (s *Server) handleAdminAddAllow(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	var b struct {
		Pattern string `json:"pattern"`
		Note    string `json:"note"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pattern := strings.TrimSpace(b.Pattern)
	if err := domain.ValidAllowPattern(pattern); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.AddAllowlist(r.Context(), pattern, strings.TrimSpace(b.Note), actor.Email); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: "allowlist.add", Detail: map[string]any{"pattern": pattern, "note": b.Note}})
	s.writeAllowlist(w, r)
}

func (s *Server) handleAdminRemoveAllow(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	pattern := r.PathValue("pattern")
	if err := s.store.RemoveAllowlist(r.Context(), pattern); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: "allowlist.remove", Detail: map[string]any{"pattern": pattern}})
	w.WriteHeader(http.StatusNoContent)
}

// handleRepoRequest: a member asks for a repository to be made deployable.
func (s *Server) handleRepoRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	repoID, err := strconv.ParseInt(r.PathValue("repoId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad repo id")
		return
	}
	var b struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &b); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := s.deploy.RequestRepo(r.Context(), actor, repoID, b.Note); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type allowRequestJSON struct {
	Repo  string    `json:"repo"`
	By    string    `json:"by"`
	Note  string    `json:"note"`
	At    time.Time `json:"at"`
	Count int       `json:"count"`
}

func (s *Server) handleAdminAllowRequests(w http.ResponseWriter, r *http.Request) {
	reqs, err := s.deploy.AllowRequests(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]allowRequestJSON, 0, len(reqs))
	for _, q := range reqs {
		out = append(out, allowRequestJSON{Repo: q.Repo, By: q.By, Note: q.Note, At: q.At, Count: q.Count})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminDismissRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	var b struct {
		Repo string `json:"repo"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.deploy.DismissRequest(r.Context(), actor, b.Repo); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- admin: scan allow list --------------------------------------------------

type scanAllowJSON struct {
	ID      string    `json:"id"`
	Note    string    `json:"note"`
	AddedBy string    `json:"addedBy"`
	AddedAt time.Time `json:"addedAt"`
}

func (s *Server) writeScanAllowlist(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListScanAllowlist(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]scanAllowJSON, 0, len(rules))
	for _, ru := range rules {
		out = append(out, scanAllowJSON{ID: ru.ID, Note: ru.Note, AddedBy: ru.AddedBy, AddedAt: ru.AddedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminScanAllowlist(w http.ResponseWriter, r *http.Request) {
	s.writeScanAllowlist(w, r)
}

func (s *Server) handleAdminAddScanAllow(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	var b struct {
		ID   string `json:"id"`
		Note string `json:"note"`
		// Where the admin was when they allowed it, for the audit trail.
		AppName    string `json:"appName"`
		Deployment int    `json:"deployment"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := domain.ValidScanAllowID(b.ID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := domain.NormalizeScanAllowID(b.ID)
	if err := s.store.AddScanAllow(r.Context(), id, strings.TrimSpace(b.Note), actor.Email); err != nil {
		s.fail(w, err)
		return
	}
	detail := map[string]any{"id": id, "note": b.Note}
	if b.AppName != "" {
		detail["app"] = b.AppName
		detail["deployment"] = b.Deployment
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: "scan.allow", AppName: b.AppName, Detail: detail})
	s.writeScanAllowlist(w, r)
}

func (s *Server) handleAdminRemoveScanAllow(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.UserFrom(r.Context())
	id := domain.NormalizeScanAllowID(r.PathValue("id"))
	if err := s.store.RemoveScanAllow(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), domain.AuditEvent{ActorID: actor.ID, ActorEmail: actor.Email, Action: "scan.unallow", Detail: map[string]any{"id": id}})
	w.WriteHeader(http.StatusNoContent)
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
