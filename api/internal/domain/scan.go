package domain

import "strings"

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
	Line      int    `json:"line"` // secrets: the line in Path
}

// ScanClass is one of the two kinds of thing the scan looks for. A
// workspace sets a policy for each, and a stopped deployment names the one
// that stopped it.
type ScanClass string

const (
	ScanVulnerabilities ScanClass = "vulnerabilities"
	ScanSecrets         ScanClass = "secrets"
)

// ClassOf is the class a finding belongs to.
func ClassOf(f ScanFinding) ScanClass {
	if f.Kind == "secret" {
		return ScanSecrets
	}
	return ScanVulnerabilities
}

// ScanPolicy is what a workspace does with the findings of one class:
// report them on the deployment, or stop the deployment.
type ScanPolicy string

const (
	// PolicyWarn reports the findings and lets the deployment go live.
	PolicyWarn ScanPolicy = "warn"
	// PolicyBlock stops the deployment.
	PolicyBlock ScanPolicy = "block"
)

func (p ScanPolicy) Valid() bool { return p == PolicyWarn || p == PolicyBlock }

// DefaultScanPolicy is what a class does when a workspace has no setting
// stored: vulnerabilities are reported, secrets stop the deployment.
func DefaultScanPolicy(c ScanClass) ScanPolicy {
	if c == ScanSecrets {
		return PolicyBlock
	}
	return PolicyWarn
}

// ScanClasses parses the stored comma-separated form. Unknown names are
// dropped and secrets sort first, so the first entry is the one to name
// when both classes apply.
func ScanClasses(s string) []ScanClass {
	var secrets, vulns []ScanClass
	for _, part := range strings.Split(s, ",") {
		switch ScanClass(strings.TrimSpace(part)) {
		case ScanSecrets:
			secrets = []ScanClass{ScanSecrets}
		case ScanVulnerabilities:
			vulns = []ScanClass{ScanVulnerabilities}
		}
	}
	return append(secrets, vulns...)
}

// JoinScanClasses is the storage form of a set of classes.
func JoinScanClasses(cs []ScanClass) string {
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		parts = append(parts, string(c))
	}
	return strings.Join(parts, ",")
}
