package deploy

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

// The edge (docs/adr/0001): every app hostname is a tenant of one of the
// platform's multi-tenant CloudFront distributions, one per runtime. A
// static or serverless deployment is an entry in the edge's key-value
// store, keyed by hostname, that the distribution's function reads on every
// request: which artifact to serve and how. A container app's tenant just
// forwards to the load balancer, which routes by host as it always has.

// ErrEdgeUnavailable: the cdn stack is not deployed, so only containers exist.
var ErrEdgeUnavailable = errors.New("static and serverless apps are not available on this platform: the edge is not deployed, so every app runs as a container")

// edgeReady reports whether tenants and the key-value store can be used.
func (s *Service) edgeReady() bool {
	return s.aws != nil && s.cfg.EdgeConfigured() && s.aws.Tenants != nil && s.aws.KeyValues != nil && s.aws.Sites != nil
}

// artifactPrefix is where a static or serverless build lands in the sites
// bucket: {slug}/{sha}.
func (s *Service) artifactPrefix(app domain.App, sha string) string {
	return app.Slug + "/" + sha
}

// tenantName is the app's tenant at the edge.
func (s *Service) tenantName(app domain.App) string { return s.cfg.PlatformName + "-app-" + app.Slug }

// DomainTenantName is a custom domain's own tenant, named after the
// hostname so it can be found again without a lookup table.
func (s *Service) DomainTenantName(host string) string {
	sum := sha1.Sum([]byte(strings.ToLower(host)))
	return s.cfg.PlatformName + "-dom-" + hex.EncodeToString(sum[:])[:12]
}

// distributionFor is the multi-tenant distribution an app's runtime lives on.
func (s *Service) distributionFor(rt domain.Runtime) string {
	switch rt.OrDefault() {
	case domain.RuntimeStatic:
		return s.cfg.CDNStaticDistribution
	case domain.RuntimeServerless:
		return s.cfg.CDNServerlessDistribution
	}
	return s.cfg.CDNContainerDistribution
}

// placeholderOrigin stands in for a serverless app's function URL until its
// first deployment creates one; a tenant's required parameters need a value.
const placeholderOrigin = "unset.lambda-url.us-east-1.on.aws"

// TenantParams are the tenant parameters an app's runtime needs: the
// serverless distribution's origins come from the app's stack outputs.
func (s *Service) TenantParams(ctx context.Context, app domain.App) (map[string]string, error) {
	if app.Runtime.OrDefault() != domain.RuntimeServerless {
		return map[string]string{}, nil
	}
	params := map[string]string{"serverHost": placeholderOrigin, "imageHost": placeholderOrigin}
	if s.aws == nil {
		return params, nil
	}
	outs, err := s.aws.Stacks.Outputs(ctx, s.stackName(app))
	if err != nil {
		return nil, err
	}
	if h := urlHost(outs["ServerUrl"]); h != "" {
		params["serverHost"] = h
	}
	if h := urlHost(outs["ImageUrl"]); h != "" {
		params["imageHost"] = h
	} else {
		params["imageHost"] = params["serverHost"]
	}
	return params, nil
}

func urlHost(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	return strings.TrimSuffix(u, "/")
}

// tenantSpec is the app's tenant as it should be right now.
func (s *Service) tenantSpec(ctx context.Context, app domain.App) (awsx.TenantSpec, error) {
	params, err := s.TenantParams(ctx, app)
	if err != nil {
		return awsx.TenantSpec{}, err
	}
	return awsx.TenantSpec{
		Name:              s.tenantName(app),
		DistributionID:    s.distributionFor(app.Runtime),
		ConnectionGroupID: s.cfg.CDNConnectionGroupID,
		Domains:           []string{s.hostname(app)},
		CertificateArn:    s.cfg.CDNCertArn,
		Parameters:        params,
		Tags:              s.tags(app),
	}, nil
}

// DomainTenantSpec is the tenant a custom domain of the app should be:
// the app's distribution and origin parameters, the domain alone, and a
// certificate CloudFront issues once the domain points at the platform.
func (s *Service) DomainTenantSpec(ctx context.Context, app domain.App, host string) (awsx.TenantSpec, error) {
	params, err := s.TenantParams(ctx, app)
	if err != nil {
		return awsx.TenantSpec{}, err
	}
	return awsx.TenantSpec{
		Name:               s.DomainTenantName(host),
		DistributionID:     s.distributionFor(app.Runtime),
		ConnectionGroupID:  s.cfg.CDNConnectionGroupID,
		Domains:            []string{strings.ToLower(host)},
		ManagedCertificate: true,
		Parameters:         params,
		Tags:               s.tags(app),
	}, nil
}

// SyncTenant makes the app's tenant match its runtime: creates it the
// first time, moves it between distributions on a runtime change, and
// refreshes a serverless app's origins after its stack changed. Custom
// domain tenants follow through the SyncDomainTenants hook. Called at the
// end of every rollout, so a runtime change moves the address only once
// the new runtime is serving; a tenant that already matches is left alone.
// A no-op without the edge.
func (s *Service) SyncTenant(ctx context.Context, app domain.App) error {
	if !s.edgeReady() || app.Kind == domain.AppKindJob {
		return nil
	}
	spec, err := s.tenantSpec(ctx, app)
	if err != nil {
		return err
	}
	if app.TenantID == "" {
		id, err := s.aws.Tenants.Create(ctx, spec)
		if err != nil {
			return fmt.Errorf("create the app's hostname at the edge: %w", err)
		}
		if err := s.store.SetAppTenant(ctx, app.ID, id); err != nil {
			return err
		}
		app.TenantID = id
	} else {
		cur, err := s.aws.Tenants.Get(ctx, app.TenantID)
		switch {
		case errors.Is(err, awsx.ErrNotFound):
			id, err := s.aws.Tenants.Create(ctx, spec)
			if err != nil {
				return fmt.Errorf("recreate the app's hostname at the edge: %w", err)
			}
			if err := s.store.SetAppTenant(ctx, app.ID, id); err != nil {
				return err
			}
			app.TenantID = id
		case err != nil:
			return fmt.Errorf("read the app's hostname at the edge: %w", err)
		case !tenantMatches(cur, spec):
			if err := s.aws.Tenants.Update(ctx, app.TenantID, spec); err != nil {
				return fmt.Errorf("update the app's hostname at the edge: %w", err)
			}
		}
	}
	if s.SyncDomainTenants != nil {
		if err := s.SyncDomainTenants(ctx, app, spec.DistributionID, spec.Parameters); err != nil {
			return fmt.Errorf("sync custom domain tenants: %w", err)
		}
	}
	return nil
}

// tenantMatches reports whether the tenant as CloudFront has it already is
// the tenant the app needs: same distribution, same hostnames, same origin
// parameters. Anything else is a change worth an update.
func tenantMatches(cur awsx.TenantInfo, want awsx.TenantSpec) bool {
	if cur.DistributionID != want.DistributionID || len(cur.Domains) != len(want.Domains) {
		return false
	}
	for i, d := range want.Domains {
		if !strings.EqualFold(cur.Domains[i].Domain, d) {
			return false
		}
	}
	for k, v := range want.Parameters {
		if cur.Parameters[k] != v {
			return false
		}
	}
	return true
}

// ReconcileTenants gives every app that predates the edge a tenant, once
// at boot. Failures are logged; the next boot tries again.
func (s *Service) ReconcileTenants(ctx context.Context) {
	if !s.edgeReady() {
		return
	}
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		s.log.Warn("reconcile tenants: list apps", "err", err)
		return
	}
	for _, app := range apps {
		if app.Status == domain.AppStatusDeleting || app.TenantID != "" {
			continue
		}
		if err := s.SyncTenant(ctx, app); err != nil {
			s.log.Warn("reconcile tenants", "app", app.Name, "err", err)
		}
	}
}

// edgeEntry is what the edge function reads for a hostname. Kept tiny:
// the store allows a kilobyte per value.
type edgeEntry struct {
	Version   int    `json:"v,omitempty"`
	ReleaseID string `json:"d,omitempty"`
	Server    string `json:"s,omitempty"`
	Image     string `json:"i,omitempty"`
	Secret    string `json:"k,omitempty"`
	Runtime   string `json:"r"`
	Artifact  string `json:"a,omitempty"` // {slug}/{sha}
	Mode      string `json:"m,omitempty"` // spa | pages
	Adapter   string `json:"ad,omitempty"`
	Paused    bool   `json:"paused,omitempty"`
}

// publishEdge writes the app's entry for its platform hostname and every
// active custom domain: the pointer flip that is a static or serverless
// deploy. With Paused set the edge serves the paused page instead.
func (s *Service) publishEdge(ctx context.Context, app domain.App, artifact string, paused bool) error {
	d := domain.Deployment{Artifact: artifact}
	if live, err := s.store.LiveDeployment(ctx, app.ID); err == nil && live.Artifact == artifact {
		d = live
	}
	return s.publishRelease(ctx, app, d, paused)
}
func (s *Service) publishRelease(ctx context.Context, app domain.App, d domain.Deployment, paused bool) error {
	return s.publishReleasePointer(ctx, app, d, paused, true)
}
func (s *Service) publishReleasePointer(ctx context.Context, app domain.App, d domain.Deployment, paused, refreshRoutes bool) error {
	artifact := d.Artifact
	if !s.edgeReady() {
		return ErrEdgeUnavailable
	}
	entry := edgeEntry{Runtime: string(app.Runtime.OrDefault()), Artifact: artifact, Mode: app.StaticMode, Paused: paused, ReleaseID: d.ID}
	if d.BuildKey != "" {
		entry.Version = 2
	}
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		entry.Adapter = s.adapterFor(app)
		entry.Server, entry.Image = d.Release["server"], d.Release["image"]
		secret, err := s.originSecret(ctx, app)
		if err != nil {
			return err
		}
		entry.Secret = secret
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	hosts := []string{s.hostname(app)}
	if s.ExtraHosts != nil {
		extra, err := s.ExtraHosts(ctx, app.ID)
		if err != nil {
			return err
		}
		hosts = append(hosts, extra...)
	}
	// Upload the exact file membership before switching any hostname. This
	// lets dotted client routes and generated server endpoints reach the app.
	if refreshRoutes {
		if err := s.publishRoutes(ctx, app, d.Artifact, d.BuildKey != ""); err != nil {
			return err
		}
	}
	values := map[string]string{}
	for _, h := range hosts {
		values[strings.ToLower(h)] = string(b)
	}
	if err := putEdgeValues(ctx, s.aws.KeyValues, values); err != nil {
		return fmt.Errorf("publish release: %w", err)
	}
	return nil
}

// PublishHost writes the app's current entry for one more hostname (a
// custom domain that just became active). Nothing to do for containers.
func (s *Service) PublishHost(ctx context.Context, app domain.App, host string) error {
	if !s.edgeReady() || app.Runtime.OrDefault() == domain.RuntimeContainer {
		return nil
	}
	live, err := s.store.LiveDeployment(ctx, app.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	paused := app.Replicas == 0
	if st, ok := s.store.(interface {
		BillingWorkloadSuspended(context.Context, string) (bool, error)
	}); ok {
		restricted, err := st.BillingWorkloadSuspended(ctx, app.ID)
		if err != nil {
			return err
		}
		paused = paused || restricted
	}
	entry := edgeEntry{Runtime: string(app.Runtime.OrDefault()), Artifact: live.Artifact, Mode: app.StaticMode, Adapter: s.adapterFor(app), Paused: paused, ReleaseID: live.ID}
	if live.BuildKey != "" {
		entry.Version = 2
	}
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		entry.Server, entry.Image = live.Release["server"], live.Release["image"]
		secret, err := s.originSecret(ctx, app)
		if err != nil {
			return err
		}
		entry.Secret = secret
	}
	b, _ := json.Marshal(entry)
	return s.aws.KeyValues.Put(ctx, strings.ToLower(host), string(b))
}

// UnpublishHost forgets a hostname at the edge.
func (s *Service) UnpublishHost(ctx context.Context, host string) error {
	if !s.edgeReady() {
		return nil
	}
	return s.aws.KeyValues.Delete(ctx, strings.ToLower(host))
}

// removeEdge forgets an app at the edge: its entries, its tenant, and its
// artifacts. Every step tolerates having been done already.
func (s *Service) removeEdge(ctx context.Context, app domain.App) error {
	if !s.edgeReady() {
		return nil
	}

	if st, ok := s.store.(interface {
		AppReleaseIDs(context.Context, string) ([]string, error)
	}); ok {
		ids, err := st.AppReleaseIDs(ctx, app.ID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			name := s.backgroundStack(app, domain.Deployment{ID: id})
			state, err := s.aws.Stacks.Status(ctx, name)
			if err != nil {
				return err
			}
			if state.State == awsx.StackMissing {
				continue
			}
			if state.State != awsx.StackInProgress {
				if err := s.aws.Stacks.Delete(ctx, name); err != nil {
					return err
				}
			}
			return errors.New("waiting for release resources to be removed")
		}
	}
	if st, ok := s.store.(interface {
		AppRoutingKeys(context.Context, string) ([]store.ExpiredRoute, error)
		DeleteRoutingKey(context.Context, string) error
	}); ok {
		keys, err := st.AppRoutingKeys(ctx, app.ID)
		if err != nil {
			return err
		}
		for _, key := range keys {
			if err := s.aws.KeyValues.Delete(ctx, key.Key); err != nil {
				return err
			}
			if err := st.DeleteRoutingKey(ctx, key.Key); err != nil {
				return err
			}
		}
	}
	hosts := []string{s.hostname(app)}
	if s.ExtraHosts != nil {
		if extra, err := s.ExtraHosts(ctx, app.ID); err == nil {
			hosts = append(hosts, extra...)
		}
	}
	for _, h := range hosts {
		if err := s.aws.KeyValues.Delete(ctx, strings.ToLower(h)); err != nil {
			return fmt.Errorf("remove %s from the edge: %w", h, err)
		}
	}
	if app.TenantID != "" {
		if err := s.aws.Tenants.Delete(ctx, app.TenantID); err != nil {
			return fmt.Errorf("remove the app's hostname from the edge: %w", err)
		}
	}
	prefixes, err := s.aws.Sites.ListPrefixes(ctx, s.cfg.CDNSitesBucket, app.Slug+"/")
	if err != nil {
		return err
	}
	for _, prefix := range prefixes {
		if err := s.deleteRoutes(ctx, app.Slug+"/"+strings.Trim(prefix, "/")); err != nil {
			return err
		}
	}
	if err := s.aws.Sites.DeletePrefix(ctx, s.cfg.CDNSitesBucket, app.Slug+"/"); err != nil {
		return fmt.Errorf("remove the app's files: %w", err)
	}
	return nil
}

// artifactExists reports whether a build for this commit is already in the
// sites bucket (its manifest), so a redeploy of a built commit skips the build.
func (s *Service) artifactExists(ctx context.Context, app domain.App, sha string) bool {
	if !s.edgeReady() || sha == "" {
		return false
	}
	ok, err := s.aws.Sites.Exists(ctx, s.cfg.CDNSitesBucket, s.artifactPrefix(app, sha)+"/manifest.json")
	return err == nil && ok
}

// keptArtifacts is how many builds a static or serverless app keeps in the
// bucket, so rollback is a pointer moved back. Older ones are removed
// after a deployment goes live.
const keptArtifacts = 10

// pruneArtifacts removes the app's oldest builds beyond keptArtifacts,
// never the one that is live. Best effort.
func (s *Service) pruneArtifacts(ctx context.Context, app domain.App, live string) {
	if !s.edgeReady() {
		return
	}
	deps, err := s.store.ListDeployments(ctx, app.ID, 200)
	if err != nil {
		return
	}
	var keep []string
	seen := map[string]bool{}
	for _, d := range deps { // newest first
		if d.Artifact == "" || seen[d.Artifact] {
			continue
		}
		seen[d.Artifact] = true
		keep = append(keep, d.Artifact)
	}
	if len(keep) <= keptArtifacts {
		return
	}
	for _, old := range keep[keptArtifacts:] {
		if old == live {
			continue
		}
		if err := s.deleteRoutes(ctx, old); err != nil {
			s.log.Warn("prune routes", "err", err)
			continue
		}
		if err := s.aws.Sites.DeletePrefix(ctx, s.cfg.CDNSitesBucket, old+"/"); err != nil {
			s.log.Warn("prune old build", "app", app.Name, "artifact", old, "err", err)
		}
	}
}

// adapterFor names the serverless adapter an app deploys through.
func (s *Service) adapterFor(app domain.App) string {
	switch app.Framework {
	case "next":
		return "opennext"
	case "nuxt":
		return "nitro"
	}
	return ""
}

// App origin keys are independent, inaccessible to other tenants, and stored
// outside env_vars so customers cannot overwrite or inject them into builds.
func (s *Service) originSecret(ctx context.Context, app domain.App) (string, error) {
	name := s.paramPrefix(app) + "/PLATFORM_ORIGIN_SECRET"
	key, err := s.aws.SSM.GetSecure(ctx, name)
	if err == nil && key != "" {
		return key, nil
	}
	if err != nil && !errors.Is(err, awsx.ErrNotFound) {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key = hex.EncodeToString(raw)
	if err := s.aws.SSM.PutSecure(ctx, name, key, s.tags(app)); err != nil {
		return "", err
	}
	return key, nil
}

type batchKeyValues interface {
	PutMany(context.Context, map[string]string) error
}

func putEdgeValues(ctx context.Context, kv awsx.KeyValues, values map[string]string) error {
	if batch, ok := kv.(batchKeyValues); ok {
		return batch.PutMany(ctx, values)
	}
	for k, v := range values {
		if err := kv.Put(ctx, k, v); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) publishRoutes(ctx context.Context, app domain.App, artifact string, required bool) error {
	if locker, ok := s.store.(workerLocker); ok {
		return locker.WithWorkerLock(ctx, "edge/publication", func(ctx context.Context) error { return s.publishRoutesOwned(ctx, app, artifact, required) })
	}
	return s.publishRoutesOwned(ctx, app, artifact, required)
}
func (s *Service) publishRoutesOwned(ctx context.Context, app domain.App, artifact string, required bool) error {
	raw, err := s.aws.Sites.Get(ctx, s.cfg.CDNSitesBucket, artifact+"/routes.json")
	if errors.Is(err, awsx.ErrNotFound) && !required {
		return nil
	} // pre-migration releases
	if err != nil {
		return err
	}
	var paths []string
	if err := json.Unmarshal(raw, &paths); err != nil {
		return err
	}
	values := map[string]string{}
	objects := map[string]string{}
	for _, p := range paths {
		decoded, decodeErr := url.PathUnescape(p)
		if decodeErr != nil || !strings.HasPrefix(p, "/") || strings.Contains(decoded, "/../") || strings.HasSuffix(decoded, "/..") || strings.ContainsAny(decoded, "\\\x00") || strings.Contains(decoded, "/./") {
			return errors.New("invalid asset path in manifest")
		}
		// Retained membership lets an old page fetch its hashed chunks.
		if immutablePath(p) {
			key := "f:" + strings.Split(artifact, "/")[0] + "/_immutable" + p
			values[key] = "1"
			objects[key] = strings.TrimPrefix(key, "f:")
			continue
		}
		values["f:"+artifact+p] = "1"
	}
	if st, ok := s.store.(interface {
		ReserveRoutingKeys(context.Context, string, string, map[string]string, map[string]string, int64) error
	}); ok {
		var size int64
		if provider, ok := s.aws.KeyValues.(interface {
			SizeBytes(context.Context) (int64, error)
		}); ok {
			size, err = provider.SizeBytes(ctx)
			if err != nil {
				return err
			}
		}
		if err := st.ReserveRoutingKeys(ctx, app.ID, artifact, values, objects, size); err != nil {
			return err
		}
	}
	if capacity, ok := s.aws.Sites.(interface {
		CheckImmutableCapacity(context.Context, string, string, string, []string) error
	}); ok {
		mode := "assets"
		if app.Runtime.OrDefault() == domain.RuntimeStatic {
			mode = "site"
		}
		var immutable []string
		for _, p := range paths {
			if immutablePath(p) {
				immutable = append(immutable, p)
			}
		}
		if err := capacity.CheckImmutableCapacity(ctx, s.cfg.CDNSitesBucket, artifact, mode, immutable); err != nil {
			return err
		}
	}
	if copier, ok := s.aws.Sites.(interface {
		RestoreImmutable(context.Context, string, string, string, string) error
	}); ok {
		mode := "assets"
		if app.Runtime.OrDefault() == domain.RuntimeStatic {
			mode = "site"
		}
		for _, p := range paths {
			if immutablePath(p) {
				if err := copier.RestoreImmutable(ctx, s.cfg.CDNSitesBucket, artifact, mode, p); err != nil {
					return err
				}
			}
		}
	}
	return putEdgeValues(ctx, s.aws.KeyValues, values)
}
func immutablePath(p string) bool {
	for _, prefix := range []string{"/assets/", "/_next/static/", "/_nuxt/", "/_astro/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func (s *Service) deleteRoutes(ctx context.Context, artifact string) error {
	raw, err := s.aws.Sites.Get(ctx, s.cfg.CDNSitesBucket, artifact+"/routes.json")
	if errors.Is(err, awsx.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var paths []string
	if err := json.Unmarshal(raw, &paths); err != nil {
		return err
	}
	for _, p := range paths {
		if immutablePath(p) {
			continue
		}
		if err := s.aws.KeyValues.Delete(ctx, "f:"+artifact+p); err != nil {
			return err
		}
	}
	return nil
}
