package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// DomainStatus is where a custom domain is on its way to serving traffic.
type DomainStatus string

const (
	// DomainPending: recorded, certificate not requested yet.
	DomainPending DomainStatus = "pending"
	// DomainIssuing: certificate requested; waiting for the customer's
	// validation CNAME and for the certificate authority.
	DomainIssuing DomainStatus = "issuing"
	// DomainActive: certificate on the listener, rule matches the host.
	DomainActive DomainStatus = "active"
	// DomainFailed: the certificate could not be issued or attached; Message says why.
	DomainFailed DomainStatus = "failed"
)

// AppDomain is a hostname of the customer's own that routes to one app.
type AppDomain struct {
	AppID           string
	Domain          string // lowercase hostname
	Status          DomainStatus
	CertificateArn  string // ACM certificate, "" until requested
	ValidationName  string // CNAME the customer must create for ACM, "" until known
	ValidationValue string
	Message         string // owner-facing reason when failed
	CreatedAt       time.Time
	ActivatedAt     *time.Time
	// TenantID is the domain's own distribution tenant at the edge, "" until
	// created. CloudFront issues its certificate once the domain points at
	// the platform; there is no validation record to create.
	TenantID string
}

// MaxDomainsPerApp is the product ceiling. The load balancer allows five
// hostnames in one rule's host-header condition and one of them is the
// app's platform address, so four custom domains is what can actually be
// routed.
const MaxDomainsPerApp = 4

// MaxHostnameLen is the DNS limit for a full name.
const MaxHostnameLen = 253

// ErrBadDomain marks a hostname that cannot be a custom domain; the message
// says what is wrong in plain English.
var ErrBadDomain = errors.New("invalid domain")

// ParseCustomDomain lowercases and validates a hostname a customer wants to
// route to an app. It must be a plain DNS name (letters, digits and dashes
// in each label, at least two labels, no wildcard, no trailing dot) and it
// must not be the platform's own base domain or anything under it: those
// names are the platform's to hand out.
func ParseCustomDomain(raw, baseDomain string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return "", fmt.Errorf("%w: enter a domain such as app.example.com", ErrBadDomain)
	}
	if strings.Contains(name, "://") || strings.Contains(name, "/") {
		return "", fmt.Errorf("%w: enter just the hostname, without https:// or a path", ErrBadDomain)
	}
	if strings.HasSuffix(name, ".") {
		return "", fmt.Errorf("%w: leave off the trailing dot", ErrBadDomain)
	}
	if strings.Contains(name, "*") {
		return "", fmt.Errorf("%w: wildcards are not supported; add each hostname on its own", ErrBadDomain)
	}
	if len(name) > MaxHostnameLen {
		return "", fmt.Errorf("%w: a hostname can be at most %d characters", ErrBadDomain, MaxHostnameLen)
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("%w: use a full hostname such as app.example.com", ErrBadDomain)
	}
	for _, l := range labels {
		if !validLabel(l) {
			return "", fmt.Errorf("%w: each part between dots may only contain letters, digits and dashes, and cannot start or end with a dash", ErrBadDomain)
		}
	}
	base := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(baseDomain), "."))
	if base != "" && (name == base || strings.HasSuffix(name, "."+base)) {
		return "", fmt.Errorf("%w: names under %s are assigned by the platform; use a domain of your own", ErrBadDomain, base)
	}
	return name, nil
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return true
}
