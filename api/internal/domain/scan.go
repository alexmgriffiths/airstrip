package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// ScanFinding is one thing the security scan reported about an image: a
// known vulnerability in a package the app ships, or a secret in its files.
// Stored on the deployment as JSON, so the tags are the storage shape too.
type ScanFinding struct {
	Kind      string `json:"kind"`      // "vuln" or "secret"
	ID        string `json:"id"`        // CVE-..., GHSA-..., or the secret rule id
	Package   string `json:"package"`   // vulnerabilities only
	Path      string `json:"path"`      // where it was found: a package file, the base image, or a source file
	Type      string `json:"type"`      // Trivy's target type: node-pkg, gomod, python-pkg, debian, ubuntu, secret...
	Class     string `json:"class"`     // lang-pkgs, os-pkgs, secret
	Installed string `json:"installed"` // version shipped
	Fixed     string `json:"fixed"`     // version(s) that fix it, comma separated as Trivy gives them
	Severity  string `json:"severity"`  // HIGH or CRITICAL
	Title     string `json:"title"`
	URL       string `json:"url"`
	Line      int    `json:"line"`    // secrets: the line in Path
	Allowed   bool   `json:"allowed"` // an admin allowed this id, so it was reported but did not block
}

// ScanAllow is an admin's decision that one vulnerability id does not block
// builds, on any app. Secrets can never be allowed.
type ScanAllow struct {
	ID      string
	Note    string
	AddedBy string
	AddedAt time.Time
}

var scanAllowIDRe = regexp.MustCompile(`^(CVE-\d{4}-\d{4,}|GHSA-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4}|[A-Za-z0-9][A-Za-z0-9._:-]{2,63})$`)

// ValidScanAllowID accepts a vulnerability id as scanners print them:
// CVE-2023-44270, GHSA-hrxh-6v49-42gf, or another vendor's id without spaces.
func ValidScanAllowID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("vulnerability id is empty")
	}
	if !scanAllowIDRe.MatchString(id) {
		return errors.New("that does not look like a vulnerability id (expected CVE-YYYY-NNNN or GHSA-xxxx-xxxx-xxxx)")
	}
	return nil
}

// NormalizeScanAllowID upper-cases CVE ids and lower-cases GHSA ids so the
// same finding is never allowed twice under two spellings.
func NormalizeScanAllowID(id string) string {
	id = strings.TrimSpace(id)
	up := strings.ToUpper(id)
	switch {
	case strings.HasPrefix(up, "CVE-"):
		return up
	case strings.HasPrefix(up, "GHSA-"):
		return strings.ToLower(id)
	}
	return id
}
