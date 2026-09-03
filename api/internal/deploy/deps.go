package deploy

import (
	"context"
	"io/fs"

	"runway/api/internal/domain"
	"runway/api/internal/ghapp"
)

// Store is the persistence the deploy service depends on. *store.Store
// satisfies it; tests use an in-memory fake.
type Store interface {
	GetAppByID(ctx context.Context, id string) (domain.App, error)
	GetAppByRepoID(ctx context.Context, repoID int64) (domain.App, error)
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
	DeleteApp(ctx context.Context, id string) error
	ListApps(ctx context.Context, ownerID string) ([]domain.App, error)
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

	ListAllowlist(ctx context.Context) ([]domain.AllowRule, error)
	// ListAuditByAction returns recent events of one kind, newest first
	// (pending allowlist requests are read back from the audit log).
	ListAuditByAction(ctx context.Context, action string, limit int) ([]domain.AuditEvent, error)

	// ListScanAllowlist is the admins' per-vulnerability allow list, handed
	// to every build as TRIVY_ALLOW.
	ListScanAllowlist(ctx context.Context) ([]domain.ScanAllow, error)
}

// GitHub is the slice of the GitHub App client the deploy service uses.
type GitHub interface {
	Configured() bool
	OrgInstallation(ctx context.Context) (int64, error)
	ListRepos(ctx context.Context, installationID int64) ([]ghapp.Repo, error)
	GetRepo(ctx context.Context, installationID, repoID int64) (ghapp.Repo, error)
	BranchHead(ctx context.Context, installationID int64, fullName, branch string) (ghapp.Head, error)
	SnapshotFS(ctx context.Context, installationID int64, fullName, ref, dir string) (fs.FS, error)
	// ReadFile fetches one file's contents at a ref; an error when it does not exist.
	ReadFile(ctx context.Context, installationID int64, fullName, ref, path string) ([]byte, error)
	FreshInstallationToken(ctx context.Context, installationID int64) (string, error)
}
