// Package domains routes hostnames of the customer's own to apps. A custom
// domain is a tenant of its own at the edge (docs/adr/0001): the same
// distribution and origin as the app's platform hostname, with a
// certificate CloudFront issues itself once the domain points at the
// platform. The customer creates one CNAME; there is no validation record.
//
// The watcher (Run) moves every domain through pending → issuing → active,
// or to failed with an owner-facing reason. It talks to AWS through the
// awsx interfaces and to the rest of the control plane through hooks, so
// deploy never imports this package and this package never imports deploy.
package domains

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/notify"
	"airstrip/api/internal/store"
	"airstrip/api/internal/telemetry"
)

var (
	ErrUnavailable = errors.New("custom domains are not available: the edge is not deployed on this platform")
	ErrTooMany     = fmt.Errorf("an app can have up to %d custom domains", domain.MaxDomainsPerApp)
	ErrTaken       = errors.New("that domain is already routed to an app")
	ErrNotWeb      = errors.New("a scheduled job has no address, so it cannot have a custom domain")
)

// BlockedError: the workspace's billing state stops it from adding a domain.
// Message is what the customer sees; Reason is the machine-readable code.
type BlockedError struct {
	Reason  string
	Message string
}

func (e *BlockedError) Error() string { return e.Message }

// Store is what the service needs from persistence.
type Store interface {
	GetAppByID(ctx context.Context, id string) (domain.App, error)
	CreateAppDomain(ctx context.Context, d *domain.AppDomain) error
	UpdateAppDomain(ctx context.Context, d domain.AppDomain) error
	DeleteAppDomain(ctx context.Context, appID, name string) error
	GetAppDomain(ctx context.Context, appID, name string) (domain.AppDomain, error)
	ListAppDomains(ctx context.Context, appID string) ([]domain.AppDomain, error)
	ListAppDomainsInProgress(ctx context.Context) ([]domain.AppDomain, error)
	ActiveAppDomains(ctx context.Context, appID string) ([]string, error)
	Audit(ctx context.Context, ev domain.AuditEvent) error
}

// Interval is how often the watcher looks at domains still in progress.
const Interval = 60 * time.Second

type Service struct {
	cfg     config.Config
	store   Store
	tenants awsx.Tenants // nil locally
	log     *slog.Logger

	// TenantSpec is the tenant a domain of an app should be: the app's
	// distribution and origin parameters, the domain, a managed
	// certificate. deploy supplies it. Required for Available.
	TenantSpec func(ctx context.Context, app domain.App, host string) (awsx.TenantSpec, error)
	// Publish writes the app's edge entry for a hostname that just became
	// active (static and serverless apps); Unpublish forgets it. nil-safe.
	Publish   func(ctx context.Context, app domain.App, host string) error
	Unpublish func(ctx context.Context, host string) error
	// Redeploy re-renders a live container app's stack so its listener rule
	// picks up the new host list. nil-safe.
	Redeploy func(ctx context.Context, appID string) error
	// Gate asks billing whether the workspace may add a domain. nil means
	// nobody is blocked. When blocked, the customer sees msg (402) and the
	// UI gets reason.
	Gate func(ctx context.Context, workspaceID string) (blocked bool, reason, msg string)
	// SlackWebhook returns the workspace's webhook URL ("" for none), for
	// the active / failed cards. nil-safe.
	SlackWebhook func(ctx context.Context, workspaceID string) string

	wake chan struct{}
}

func New(cfg config.Config, st Store, tenants awsx.Tenants, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: st, tenants: tenants, log: log, wake: make(chan struct{}, 1)}
}

// Available reports whether domains can actually be served here.
func (s *Service) Available() bool {
	return s.tenants != nil && s.TenantSpec != nil && s.cfg.EdgeConfigured()
}

// List returns an app's custom domains, oldest first.
func (s *Service) List(ctx context.Context, appID string) ([]domain.AppDomain, error) {
	return s.store.ListAppDomains(ctx, appID)
}

// ActiveHosts returns the hostnames the app's listener rule must match
// besides its platform address; what the stack renderer asks for.
func (s *Service) ActiveHosts(ctx context.Context, appID string) ([]string, error) {
	return s.store.ActiveAppDomains(ctx, appID)
}

// RouteTarget is what the customer points the domain at: the app's
// platform address.
func (s *Service) RouteTarget(app domain.App) string { return app.Slug + "." + s.cfg.BaseDomain }

// Add records a domain as pending; the watcher makes its tenant.
func (s *Service) Add(ctx context.Context, actor domain.User, app domain.App, raw string) (domain.AppDomain, error) {
	if app.Kind == domain.AppKindJob {
		return domain.AppDomain{}, ErrNotWeb
	}
	name, err := domain.ParseCustomDomain(raw, s.cfg.BaseDomain)
	if err != nil {
		return domain.AppDomain{}, err
	}
	if !s.Available() {
		return domain.AppDomain{}, ErrUnavailable
	}
	if s.Gate != nil {
		if blocked, reason, msg := s.Gate(ctx, app.WorkspaceID); blocked {
			return domain.AppDomain{}, &BlockedError{Reason: reason, Message: msg}
		}
	}
	existing, err := s.store.ListAppDomains(ctx, app.ID)
	if err != nil {
		return domain.AppDomain{}, err
	}
	if len(existing) >= domain.MaxDomainsPerApp {
		return domain.AppDomain{}, ErrTooMany
	}
	d := domain.AppDomain{AppID: app.ID, Domain: name, Status: domain.DomainPending}
	if err := s.store.CreateAppDomain(ctx, &d); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return domain.AppDomain{}, ErrTaken
		}
		return domain.AppDomain{}, err
	}
	s.audit(ctx, actor, "domain.add", app, map[string]any{"domain": name})
	s.poke()
	return d, nil
}

// Remove deletes the domain's tenant, forgets the domain, and redeploys
// the app if the domain was being routed.
func (s *Service) Remove(ctx context.Context, actor domain.User, app domain.App, raw string) error {
	name := strings.ToLower(strings.TrimSpace(raw))
	d, err := s.store.GetAppDomain(ctx, app.ID, name)
	if err != nil {
		return err
	}
	if d.TenantID != "" && s.tenants != nil {
		if err := s.tenants.Delete(ctx, d.TenantID); err != nil {
			return fmt.Errorf("remove the domain from the edge: %w", err)
		}
	}
	if s.Unpublish != nil {
		if err := s.Unpublish(ctx, name); err != nil {
			s.log.Warn("unpublish domain at the edge", "domain", name, "err", err)
		}
	}
	if err := s.store.DeleteAppDomain(ctx, app.ID, name); err != nil {
		return err
	}
	s.audit(ctx, actor, "domain.remove", app, map[string]any{"domain": name, "status": string(d.Status)})
	if d.Status == domain.DomainActive {
		s.redeploy(ctx, app)
	}
	return nil
}

// RemoveTenants deletes every custom-domain tenant of an app and forgets
// the domains at the edge; what deploy calls when the app is deleted, so
// the domains can be added to another app. The rows go with the app.
func (s *Service) RemoveTenants(ctx context.Context, appID string) error {
	list, err := s.store.ListAppDomains(ctx, appID)
	if err != nil {
		return err
	}
	for _, d := range list {
		if d.TenantID != "" && s.tenants != nil {
			if err := s.tenants.Delete(ctx, d.TenantID); err != nil {
				return fmt.Errorf("%s: %w", d.Domain, err)
			}
		}
		if s.Unpublish != nil {
			if err := s.Unpublish(ctx, d.Domain); err != nil {
				s.log.Warn("unpublish domain at the edge", "domain", d.Domain, "err", err)
			}
		}
	}
	return nil
}

// RefreshTenants moves an app's domain tenants with the app: the
// distribution its runtime lives on and the origin parameters. What deploy
// calls through its SyncDomainTenants hook after a runtime change or a
// serverless stack operation.
func (s *Service) RefreshTenants(ctx context.Context, app domain.App, distributionID string, params map[string]string) error {
	if s.tenants == nil {
		return nil
	}
	list, err := s.store.ListAppDomains(ctx, app.ID)
	if err != nil {
		return err
	}
	var firstErr error
	for _, d := range list {
		if d.TenantID == "" {
			continue
		}
		spec, err := s.TenantSpec(ctx, app, d.Domain)
		if err != nil {
			return err
		}
		spec.DistributionID, spec.Parameters = distributionID, params
		if err := s.tenants.Update(ctx, d.TenantID, spec); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", d.Domain, err)
		}
	}
	return firstErr
}

// Reconcile queues every active domain that has no tenant yet (one from
// before the edge existed) so the watcher makes one. Once, at boot.
func (s *Service) Reconcile(ctx context.Context) {
	if !s.Available() {
		return
	}
	rows, err := s.store.ListAppDomainsInProgress(ctx)
	if err != nil {
		return
	}
	_ = rows
	s.poke()
}

// Run drives every pending or issuing domain forward once a minute (or
// sooner, when one is added) until ctx ends. Nothing in progress means one
// cheap query per interval and no AWS calls.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// Tick advances every domain in progress by one step. Exported so tests can
// drive the state machine without a clock.
func (s *Service) Tick(ctx context.Context) {
	ctx, span := telemetry.Tracer().Start(ctx, "domains.tick")
	defer span.End()
	rows, err := s.store.ListAppDomainsInProgress(ctx)
	if err != nil {
		s.log.Warn("list domains in progress", "err", err)
		return
	}
	if len(rows) == 0 || !s.Available() {
		return
	}
	for _, d := range rows {
		if ctx.Err() != nil {
			return
		}
		app, err := s.store.GetAppByID(ctx, d.AppID)
		if err != nil {
			s.log.Warn("domain's app", "domain", d.Domain, "err", err)
			continue
		}
		if err := s.advance(ctx, app, d); err != nil {
			s.log.Warn("advance domain", "domain", d.Domain, "status", d.Status, "err", err)
		}
	}
}

func (s *Service) advance(ctx context.Context, app domain.App, d domain.AppDomain) error {
	if d.Status == domain.DomainPending || d.TenantID == "" {
		spec, err := s.TenantSpec(ctx, app, d.Domain)
		if err != nil {
			return err
		}
		id, err := s.tenants.Create(ctx, spec)
		if err != nil {
			// Left pending: retried next tick, with the reason visible meanwhile.
			d.Message = "Setting the domain up at the edge failed; retrying. " + err.Error()
			_ = s.store.UpdateAppDomain(ctx, d)
			return fmt.Errorf("create tenant: %w", err)
		}
		d.TenantID, d.Status, d.Message = id, domain.DomainIssuing, waitingMessage(d.Domain, s.RouteTarget(app))
		if err := s.store.UpdateAppDomain(ctx, d); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				// Removed while the request was in flight: do not leave a stray tenant.
				_ = s.tenants.Delete(ctx, id)
				return nil
			}
			return err
		}
	}

	info, err := s.tenants.Get(ctx, d.TenantID)
	if errors.Is(err, awsx.ErrNotFound) {
		return s.fail(ctx, app, d, "The domain was removed from the edge outside "+s.cfg.ProductName+". Remove this domain and add it again.")
	}
	if err != nil {
		return fmt.Errorf("read tenant: %w", err)
	}
	d.CertificateArn = info.CertificateArn
	switch info.Certificate {
	case "issued":
		now := time.Now()
		d.Status, d.ActivatedAt, d.Message = domain.DomainActive, &now, ""
		if err := s.store.UpdateAppDomain(ctx, d); err != nil {
			return err
		}
		s.audit(ctx, domain.User{}, "domain.active", app, map[string]any{"domain": d.Domain})
		if s.Publish != nil {
			if err := s.Publish(ctx, app, d.Domain); err != nil {
				s.log.Warn("publish domain at the edge", "domain", d.Domain, "err", err)
			}
		}
		s.redeploy(ctx, app)
		s.notify(ctx, app, d.Domain, notify.DomainActive, "")
		return nil
	case "validation-timed-out":
		return s.fail(ctx, app, d, "The domain did not point at "+s.RouteTarget(app)+" within 72 hours, so the certificate request expired. Create the CNAME at your DNS provider, then remove this domain and add it again.")
	case "failed", "expired", "revoked", "inactive":
		return s.fail(ctx, app, d, "The certificate authority declined the request ("+strings.ReplaceAll(info.Certificate, "-", " ")+").")
	}
	// pending-validation (or a status this version does not know): waiting
	// on the customer's CNAME.
	msg := waitingMessage(d.Domain, s.RouteTarget(app))
	if d.Message != msg {
		d.Message = msg
		return s.store.UpdateAppDomain(ctx, d)
	}
	return nil
}

func waitingMessage(host, target string) string {
	return "Waiting for " + host + " to point at " + target + ". The certificate is issued on its own once it does."
}

func (s *Service) fail(ctx context.Context, app domain.App, d domain.AppDomain, msg string) error {
	d.Status, d.Message = domain.DomainFailed, msg
	if err := s.store.UpdateAppDomain(ctx, d); err != nil {
		return err
	}
	s.audit(ctx, domain.User{}, "domain.failed", app, map[string]any{"domain": d.Domain, "message": msg})
	s.notify(ctx, app, d.Domain, notify.DomainFailed, msg)
	return nil
}

func (s *Service) redeploy(ctx context.Context, app domain.App) {
	if s.Redeploy == nil || app.Runtime.OrDefault() != domain.RuntimeContainer {
		return
	}
	if err := s.Redeploy(ctx, app.ID); err != nil {
		s.log.Warn("redeploy after domain change", "app", app.Name, "err", err)
	}
}

func (s *Service) audit(ctx context.Context, actor domain.User, action string, app domain.App, detail map[string]any) {
	ev := domain.AuditEvent{WorkspaceID: app.WorkspaceID, ActorID: actor.ID, ActorEmail: actor.Email, Action: action, AppID: app.ID, AppName: app.Name, Detail: detail}
	if actor.ID == "" && actor.Email == "" {
		ev.ActorEmail = "platform"
	}
	if err := s.store.Audit(ctx, ev); err != nil {
		s.log.Error("audit write failed", "err", err, "action", action)
	}
}

// notify posts the card if the app has not opted out and the workspace has
// a webhook. Failures are logged, never surfaced.
func (s *Service) notify(ctx context.Context, app domain.App, host string, ev notify.DomainEvent, reason string) {
	if !app.Notify || s.SlackWebhook == nil {
		return
	}
	url := s.SlackWebhook(ctx, app.WorkspaceID)
	if url == "" {
		return
	}
	msg := notify.Domain(app.Name, host, ev, reason, s.cfg.PublicURL+"/apps/"+app.Name+"/domains")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := notify.Send(ctx, url, msg); err != nil {
			s.log.Warn("slack notification failed", "app", app.Name, "domain", host, "err", err)
		}
	}()
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
