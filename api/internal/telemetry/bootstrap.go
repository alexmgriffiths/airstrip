package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

// The self-hosted backend (OpenObserve, the infra telemetry stack) is
// bootstrapped by the control plane the way the pooler is: the parameters
// exist as placeholders before either runs, the control plane fills them in
// at boot, and the backend's task reads them as secrets. This file is the
// password half, which has to happen before Init so the control plane's own
// exporters can authenticate; the database half lives in deploy, once the
// admin connection exists.

// Params is the slice of the SSM client the bootstrap needs.
type Params interface {
	PutSecure(ctx context.Context, name, value string, tags map[string]string) error
	GetSecure(ctx context.Context, name string) (string, error)
}

// Names are the parameters under the telemetry root (see infra/internal/outputs).
type Names struct{ RootPassword, MetaDSN string }

func NamesUnder(root string) Names {
	root = strings.TrimRight(root, "/")
	return Names{RootPassword: root + "/root-password", MetaDSN: root + "/meta-dsn"}
}

// EnsureRootPassword returns the backend's root password, issuing one into
// SSM the first time (a missing or placeholder parameter). It is never
// rotated here; rotation is a deliberate act.
func EnsureRootPassword(ctx context.Context, p Params, n Names, tags map[string]string) (string, error) {
	v, err := p.GetSecure(ctx, n.RootPassword)
	if err != nil && !isNotFound(err) {
		return "", err
	}
	if v != "" && v != placeholder {
		return v, nil
	}
	if v, err = RandomSecret(); err != nil {
		return "", err
	}
	if err := p.PutSecure(ctx, n.RootPassword, v, tags); err != nil {
		return "", err
	}
	return v, nil
}

// RandomSecret is 24 random bytes, URL-safe, for a login the platform
// issues to itself.
func RandomSecret() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// BasicAuthHeader is the OTEL_EXPORTER_OTLP_HEADERS entry that signs the
// control plane in to the backend's ingest API.
func BasicAuthHeader(user, password string) string {
	return "Authorization=Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// isNotFound lets a Params implementation signal a missing parameter with
// any error whose text says "not found"; awsx.ErrNotFound does.
func isNotFound(err error) bool {
	return err != nil && (errors.Is(err, errNotFound) || strings.Contains(strings.ToLower(err.Error()), "not found"))
}

var errNotFound = errors.New("not found")
