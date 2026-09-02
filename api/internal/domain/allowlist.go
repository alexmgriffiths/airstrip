package domain

import (
	"errors"
	"path"
	"strings"
	"time"
)

// AllowRule is one entry in the repository allowlist. Pattern is a shell
// glob matched against the repository name without the org ("sandbox-*",
// "landing-page"), or against the full name when it contains a slash.
type AllowRule struct {
	Pattern string
	Note    string
	AddedBy string
	AddedAt time.Time
}

// ValidAllowPattern rejects patterns that are empty, malformed, or so broad
// they would defeat the point ("*" alone is allowed only deliberately: the
// UI warns, the API accepts, the audit log records it).
func ValidAllowPattern(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return errors.New("pattern is empty")
	}
	if len(p) > 200 {
		return errors.New("pattern is too long")
	}
	if strings.ContainsAny(p, " \t\n") {
		return errors.New("pattern may not contain whitespace")
	}
	if _, err := path.Match(p, ""); err != nil {
		return errors.New("pattern is not a valid glob: " + err.Error())
	}
	return nil
}

// RepoAllowed reports whether a repository matches any rule. fullName is
// "org/name". Matching is case-insensitive.
func RepoAllowed(fullName string, rules []AllowRule) bool {
	full := strings.ToLower(fullName)
	name := full
	if i := strings.LastIndexByte(full, '/'); i >= 0 {
		name = full[i+1:]
	}
	for _, r := range rules {
		p := strings.ToLower(strings.TrimSpace(r.Pattern))
		target := name
		if strings.Contains(p, "/") {
			target = full
		}
		if ok, _ := path.Match(p, target); ok {
			return true
		}
	}
	return false
}
