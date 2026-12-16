package deploy

import (
	"context"
	"io/fs"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/ghapp"
	"airstrip/api/internal/store"
)

// Store is the persistence the deploy service depends on. *store.Store
// satisfies it; tests use an in-memory fake.
type Store interface {
	GetAppByID(ctx context.Context, id string) (domain.App, error)
	ListAppsByRepoID(ctx context.Context, repoID int64) ([]domain.App, error)
	CreateApp(ctx context.Context, a *domain.App) error
	UpdateAppSettings(ctx context.Context, a domain.App) error
	UpdateAppRepo(ctx context.Context, id, fullName, defaultBranch string) error
	SetAppStatus(ctx context.Context, id string, status domain.AppStatus) error
	SetAppHasDatabase(ctx context.Context, id string, has bool) error
	SetAppHasCache(ctx context.Context, id string, has bool) error
	SetAppStorage(ctx context.Context, id string, has bool, retentionDays int) error
	SetAppNotify(ctx context.Context, id string, on bool) error
	SetAppConfigManaged(ctx context.Context, id string, keys []string) error
	SetAppIcon(ctx context.Context, id string, data []byte, contentType string) error
	SetPendingPush(ctx context.Context, id, sha, message string) error
	// The runtime (docs/adr/0001): what detection last said, the banner
	// about a forced move, the stack shape last applied, the edge tenant.
	SetAppDetectedRuntime(ctx context.Context, id string, detected domain.Runtime, reason string) error
	SetRuntimeNotice(ctx context.Context, id, notice string) error
	SetAppShapeHash(ctx context.Context, id, hash string) error
	SetAppTenant(ctx context.Context, id, tenantID string) error
	DeleteApp(ctx context.Context, id string) error
	// ListApps returns one workspace's apps, or every app when workspaceID is empty.
	ListApps(ctx context.Context, workspaceID string) ([]domain.App, error)
	ListAppsByStatus(ctx context.Context, status domain.AppStatus) ([]domain.App, error)

	CreateDeployment(ctx context.Context, d *domain.Deployment) error
	GetDeploymentByID(ctx context.Context, id string) (domain.Deployment, error)
	HasInProgress(ctx context.Context, appID string) (bool, error)
	LiveDeployment(ctx context.Context, appID string) (domain.Deployment, error)
	ListInProgress(ctx context.Context) ([]domain.Deployment, error)
	ListDeployments(ctx context.Context, appID string, limit int) ([]domain.Deployment, error)
	UpdateDeployment(ctx context.Context, d domain.Deployment) error
	SupersedeOthers(ctx context.Context, appID, liveID string) error

	ListEnvVars(ctx context.Context, appID string) ([]domain.EnvVar, error)
	UpsertEnvVar(ctx context.Context, appID, key, updatedBy string) error
	DeleteEnvVar(ctx context.Context, appID, key string) error

	Audit(ctx context.Context, ev domain.AuditEvent) error

	// Scheduled jobs are rendered into the app's stack, so the rollout reads them.
	ListCronJobs(ctx context.Context, appID string) ([]domain.CronJob, error)

	// GetWorkspace carries the scan policy each build is run under.
	GetWorkspace(ctx context.Context, id string) (domain.Workspace, error)

	// GitHub App installations: a workspace's, every one, the apps a push
	// from one reaches, and the boot-time adoption of a workspace's only one.
	ListWorkspaceInstallations(ctx context.Context, workspaceID string) ([]domain.GitHubInstallation, error)
	ListInstallations(ctx context.Context) ([]store.InstallationSummary, error)
	UpsertInstallation(ctx context.Context, in domain.GitHubInstallation) error
	ListAppsForPush(ctx context.Context, repoID, installationID int64) ([]domain.App, error)
	SetAppInstallation(ctx context.Context, appID string, installationID int64) error
	AdoptInstallations(ctx context.Context) (int, error)
}

// GitHub is the slice of the GitHub App client the deploy service uses.
type GitHub interface {
	Configured() bool
	// GetInstallation is GitHub's record of one installation of the App.
	GetInstallation(ctx context.Context, installationID int64) (ghapp.Installation, error)
	ListReposFor(ctx context.Context, installationID int64) ([]ghapp.Repo, error)
	GetRepo(ctx context.Context, installationID, repoID int64) (ghapp.Repo, error)
	BranchHead(ctx context.Context, installationID int64, fullName, branch string) (ghapp.Head, error)
	SnapshotFor(ctx context.Context, installationID int64, fullName, ref, dir string) (fs.FS, error)
	// ReadFile fetches one file's contents at a ref; an error when it does not exist.
	ReadFile(ctx context.Context, installationID int64, fullName, ref, path string) ([]byte, error)
	FreshInstallationToken(ctx context.Context, installationID int64) (string, error)
}
