// Package features is the control plane's feature-flag registry, evaluated
// through OpenFeature (github.com/open-feature/go-sdk). Every flag is
// declared here with a default; the values come from the FEATURE_FLAGS
// setting (a JSON object of key → bool: the environment locally, an SSM
// SecureString under the control-plane prefix in AWS, re-read on a timer so
// a flip needs no restart), or from any OFREP server when OFREP_URL is set
// (Flipt in the local docker-compose setup; Flipt, flagd or GO Feature Flag
// in production). Any other OpenFeature provider can replace either without
// touching a call site.
package features

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/open-feature/go-sdk-contrib/providers/ofrep"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

// Flag keys. Add a new flag here and to defaults; nowhere else.
const (
	// AppSignInGating puts web apps behind a sign-in (ALB authenticate-oidc
	// via Dex). Off by default: with it off every app is public and the Dex
	// stack is not needed.
	AppSignInGating  = "app-sign-in-gating"
	CustomDomains    = "custom-domains"
	ReliableTier     = "reliable-tier"
	WorkspaceInvites = "workspace-invites"
	ScheduledJobs    = "scheduled-jobs"
)

// defaults is the registry: every known flag and its value when nothing
// overrides it. Unknown keys always evaluate to false.
var defaults = map[string]bool{
	AppSignInGating:  false,
	CustomDomains:    true,
	ReliableTier:     true,
	WorkspaceInvites: true,
	ScheduledJobs:    true,
}

// Keys lists the registered flags, sorted.
func Keys() []string {
	keys := make([]string, 0, len(defaults))
	for k := range defaults {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Context is what a flag may be targeted on: the calling user and their
// current workspace. The zero value is a global evaluation.
type Context struct {
	WorkspaceID string
	UserID      string
}

func (c Context) evaluation() openfeature.EvaluationContext {
	attrs := map[string]any{}
	if c.WorkspaceID != "" {
		attrs["workspaceId"] = c.WorkspaceID
	}
	if c.UserID != "" {
		attrs["userId"] = c.UserID
	}
	// The targeting key is the user when there is one, else the workspace.
	key := c.UserID
	if key == "" {
		key = c.WorkspaceID
	}
	if key == "" {
		return openfeature.NewTargetlessEvaluationContext(attrs)
	}
	return openfeature.NewEvaluationContext(key, attrs)
}

// Config drives Init.
type Config struct {
	// Overrides is the FEATURE_FLAGS value from the environment: a JSON
	// object of key → bool. Empty means defaults.
	Overrides string
	// Source, when set, returns the current FEATURE_FLAGS value (the SSM
	// parameter in AWS); Init re-reads it every Interval so a flip needs no
	// restart. A read error keeps the last good values.
	Source   func(ctx context.Context) (string, error)
	Interval time.Duration
	// OFREPURL, when set, makes an OFREP server (OpenFeature Remote
	// Evaluation Protocol: Flipt, flagd, GO Feature Flag, ...) the provider
	// instead of the in-memory one. Every evaluation is a request to it, so
	// a toggle there applies at once and Source is not polled. OFREPHeaders
	// ("key=value,key=value") go on every request: an API key, or
	// X-Flipt-Namespace for Flipt. If the server cannot be reached at
	// startup the in-memory provider is installed instead and a warning
	// says so.
	OFREPURL     string
	OFREPHeaders string
	Log          *slog.Logger
}

const domain = "airstrip"

var (
	mu      sync.Mutex
	current = map[string]bool{}
	client  = openfeature.NewClient(domain)
)

func init() {
	// Defaults apply even before Init runs (tests, tools).
	_ = apply(map[string]bool{})
}

// Init sets the OpenFeature provider from the defaults overridden by
// cfg.Overrides, and, when cfg.Source is set, keeps reloading it on a timer
// until ctx ends. A malformed override is an error; nothing is set then.
func Init(ctx context.Context, cfg Config) error {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	overrides, err := parse(cfg.Overrides)
	if err != nil {
		return fmt.Errorf("FEATURE_FLAGS: %w", err)
	}
	if cfg.Source != nil {
		if raw, err := cfg.Source(ctx); err != nil {
			log.Warn("feature flags: read source; using environment value", "err", err)
		} else if fromSource, err := parse(raw); err != nil {
			log.Warn("feature flags: source is not a JSON object; using environment value", "err", err)
		} else {
			overrides = fromSource
		}
	}
	if cfg.OFREPURL != "" {
		if err := useOFREP(ctx, cfg.OFREPURL, cfg.OFREPHeaders); err != nil {
			log.Warn("feature flags: OFREP server unavailable; using in-memory provider", "url", cfg.OFREPURL, "err", err)
		} else {
			log.Info("feature flags", "provider", "ofrep", "url", cfg.OFREPURL)
			return nil
		}
	}
	if err := apply(overrides); err != nil {
		return err
	}
	log.Info("feature flags", "flags", current)
	if cfg.Source != nil {
		interval := cfg.Interval
		if interval <= 0 {
			interval = time.Minute
		}
		go reloadLoop(ctx, cfg.Source, interval, log)
	}
	return nil
}

func reloadLoop(ctx context.Context, source func(context.Context) (string, error), interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			raw, err := source(ctx)
			if err != nil {
				log.Warn("feature flags: reload", "err", err)
				continue
			}
			overrides, err := parse(raw)
			if err != nil {
				log.Warn("feature flags: reload; value is not a JSON object", "err", err)
				continue
			}
			if changed(overrides) {
				if err := apply(overrides); err != nil {
					log.Warn("feature flags: reload", "err", err)
					continue
				}
				log.Info("feature flags changed", "flags", current)
			}
		}
	}
}

// parse reads a FEATURE_FLAGS value. Empty (or the "{}" placeholder) is no
// overrides. Unknown keys are dropped: they cannot switch anything on.
func parse(raw string) (map[string]bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]bool{}, nil
	}
	var m map[string]bool
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("expected a JSON object of flag → true/false: %w", err)
	}
	out := map[string]bool{}
	for k, v := range m {
		if _, known := defaults[k]; known {
			out[k] = v
		}
	}
	return out, nil
}

func changed(overrides map[string]bool) bool {
	mu.Lock()
	defer mu.Unlock()
	for k, d := range defaults {
		v, ok := overrides[k]
		if !ok {
			v = d
		}
		if current[k] != v {
			return true
		}
	}
	return false
}

// apply installs an in-memory provider holding defaults overridden by
// overrides, and waits for it to be ready.
func apply(overrides map[string]bool) error {
	mu.Lock()
	defer mu.Unlock()
	next := make(map[string]bool, len(defaults))
	flags := make(map[string]memprovider.InMemoryFlag, len(defaults))
	for k, d := range defaults {
		v, ok := overrides[k]
		if !ok {
			v = d
		}
		next[k] = v
		variant := "off"
		if v {
			variant = "on"
		}
		flags[k] = memprovider.InMemoryFlag{
			Key:            k,
			State:          memprovider.Enabled,
			DefaultVariant: variant,
			Variants:       map[string]any{"on": true, "off": false},
		}
	}
	if err := openfeature.SetNamedProviderAndWait(domain, memprovider.NewInMemoryProvider(flags)); err != nil {
		return fmt.Errorf("feature flags: set provider: %w", err)
	}
	current = next
	return nil
}

// useOFREP installs the OFREP provider against url, first checking the
// server answers: it evaluates one registered flag and treats anything but
// a resolution ("flag not found" included: the server is up, the flag is
// just not there yet) as the server being unreachable.
func useOFREP(ctx context.Context, url, headers string) error {
	opts := []ofrep.Option{ofrep.WithTimeout(5 * time.Second)}
	for k, v := range ParseHeaders(headers) {
		opts = append(opts, ofrep.WithHeader(k, v))
	}
	p := ofrep.NewProvider(strings.TrimRight(url, "/"), opts...)
	probe := p.BooleanEvaluation(ctx, Keys()[0], false, openfeature.FlattenedContext{})
	if probe.Reason == openfeature.ErrorReason {
		// The SDK keeps the code private; Error() is "CODE: message".
		if msg := probe.ResolutionError.Error(); !strings.HasPrefix(msg, string(openfeature.FlagNotFoundCode)) {
			return errors.New(msg)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if err := openfeature.SetNamedProviderAndWait(domain, p); err != nil {
		return fmt.Errorf("set provider: %w", err)
	}
	current = map[string]bool{}
	return nil
}

// ParseHeaders reads an OFREP_HEADERS value: "key=value,key=value", the
// same shape as OTEL_EXPORTER_OTLP_HEADERS. Malformed entries are dropped.
func ParseHeaders(raw string) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(kv, "=")
		if k = strings.TrimSpace(k); ok && k != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// Enabled evaluates one flag for ec. Unknown keys are false; a registered
// key the provider cannot answer (an OFREP server without it, say) gets the
// registry default.
func Enabled(ctx context.Context, key string, ec Context) bool {
	d, known := defaults[key]
	if !known {
		return false
	}
	v, err := client.BooleanValue(ctx, key, d, ec.evaluation())
	if err != nil {
		return d
	}
	return v
}

// Snapshot evaluates every registered flag for ec, for the API.
func Snapshot(ctx context.Context, ec Context) map[string]bool {
	out := make(map[string]bool, len(defaults))
	for k := range defaults {
		out[k] = Enabled(ctx, k, ec)
	}
	return out
}

// Set overrides one flag for the rest of the process; for tests. It returns
// a function that restores the previous value.
func Set(key string, on bool) (restore func()) {
	mu.Lock()
	prev := make(map[string]bool, len(current))
	for k, v := range current {
		prev[k] = v
	}
	mu.Unlock()
	next := make(map[string]bool, len(prev))
	for k, v := range prev {
		next[k] = v
	}
	next[key] = on
	_ = apply(next)
	return func() { _ = apply(prev) }
}
