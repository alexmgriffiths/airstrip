package domain

import "time"

// GitHubInstallation is one installation of the platform's GitHub App on a
// GitHub organization or user account. A workspace lists and deploys the
// repositories its installations can see; an installation belongs to at
// most one workspace. WorkspaceID is "" while nobody has attached it.
type GitHubInstallation struct {
	ID           int64 // GitHub's installation id
	WorkspaceID  string
	AccountLogin string
	AccountType  string // "Organization" or "User"
	AccountID    int64
	InstalledAt  time.Time
	Suspended    bool
}

const (
	GitHubAccountOrganization = "Organization"
	GitHubAccountUser         = "User"
)

// NormalizeGitHubAccountType maps whatever GitHub sent onto the two values
// the table accepts.
func NormalizeGitHubAccountType(t string) string {
	if t == GitHubAccountUser {
		return GitHubAccountUser
	}
	return GitHubAccountOrganization
}
