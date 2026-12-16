package deploy

// GitHub App installations: the boot-time reconciliation that gives apps
// created before per-workspace installations their workspace's one, and
// fills in account details for rows the migration created bare.

import (
	"context"
	"time"

	"airstrip/api/internal/domain"
)

// SyncInstallations runs once at boot. Apps that do not know their
// installation adopt the one installation attached to their workspace
// (when there is exactly one); installation rows with no account details
// yet are refreshed from GitHub. Failures are logged, never fatal.
func (s *Service) SyncInstallations(ctx context.Context) {
	if n, err := s.store.AdoptInstallations(ctx); err != nil {
		s.log.Warn("adopt installations", "err", err)
	} else if n > 0 {
		s.log.Info("apps adopted their workspace's GitHub installation", "apps", n)
	}
	if !s.gh.Configured() {
		return
	}
	rows, err := s.store.ListInstallations(ctx)
	if err != nil {
		s.log.Warn("list installations", "err", err)
		return
	}
	for _, row := range rows {
		if row.AccountLogin != "" {
			continue
		}
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		in, err := s.gh.GetInstallation(c, row.ID)
		cancel()
		if err != nil {
			s.log.Warn("refresh installation", "installation", row.ID, "err", err)
			continue
		}
		if err := s.store.UpsertInstallation(ctx, domain.GitHubInstallation{
			ID: in.ID, WorkspaceID: row.WorkspaceID, AccountLogin: in.Account.Login, AccountType: in.Account.Type,
			AccountID: in.Account.ID, InstalledAt: in.CreatedAt, Suspended: in.Suspended(),
		}); err != nil {
			s.log.Warn("store installation", "installation", row.ID, "err", err)
		}
	}
}
