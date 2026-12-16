// Package scan reads the security scan's verdict back out of a build log and
// explains it in plain words: what was found, in which package, and what the
// person who pushed can do about it. The buildspec writes one SCAN_FINDING
// line per finding and one SCAN_VERDICT line with the totals; nothing else in
// the log is looked at.
package scan

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"airstrip/api/internal/domain"
)

const (
	FindingPrefix = "SCAN_FINDING "
	VerdictPrefix = "SCAN_VERDICT "
	// LogFilter is the CloudWatch filter pattern that returns only those lines.
	LogFilter = `?"SCAN_FINDING " ?"SCAN_VERDICT "`
	maxStored = 200
)

// Verdict is the totals line. Vulnerabilities and Secrets count the
// findings of each class; Blocking names the classes whose workspace policy
// was "block" and which therefore stopped the build. Blocked is only
// written by builds from before per-workspace policies, and is read so
// their deployments still explain themselves.
type Verdict struct {
	Total           int                `json:"total"`
	Blocked         int                `json:"blocked"`
	Vulnerabilities int                `json:"vulnerabilities"`
	Secrets         int                `json:"secrets"`
	Blocking        []domain.ScanClass `json:"blocking"`
}

// BlockedClasses is which classes stopped the build, secrets first. A
// verdict from a build that started before per-workspace policies carries
// no "blocking" key; that gate stopped on anything it found, so the classes
// are taken from the findings themselves.
func BlockedClasses(findings []domain.ScanFinding, v *Verdict) []domain.ScanClass {
	if v == nil {
		return nil
	}
	if v.Blocking != nil {
		return domain.ScanClasses(domain.JoinScanClasses(v.Blocking))
	}
	if v.Blocked == 0 {
		return nil
	}
	var seen string
	for _, f := range findings {
		seen += string(domain.ClassOf(f)) + ","
	}
	if classes := domain.ScanClasses(seen); len(classes) > 0 {
		return classes
	}
	// Nothing could be read back, but something stopped the build: name the
	// class that stops one everywhere by default.
	return []domain.ScanClass{domain.ScanSecrets}
}

// Parse pulls findings and the verdict out of log lines. The verdict is nil
// when the gate never wrote one (the build died earlier, or the log has not
// caught up yet).
func Parse(lines []string) ([]domain.ScanFinding, *Verdict) {
	var findings []domain.ScanFinding
	var verdict *Verdict
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, FindingPrefix):
			var f domain.ScanFinding
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, FindingPrefix)), &f); err == nil && f.ID != "" {
				if len(findings) < maxStored {
					findings = append(findings, f)
				}
			}
		case strings.HasPrefix(line, VerdictPrefix):
			var v Verdict
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, VerdictPrefix)), &v); err == nil {
				verdict = &v
			}
		}
	}
	sort.SliceStable(findings, func(i, j int) bool {
		// Critical before high, then by package.
		if findings[i].Severity != findings[j].Severity {
			return findings[i].Severity == "CRITICAL"
		}
		return findings[i].Package < findings[j].Package
	})
	return findings, verdict
}

// Summary is the one-line reason shown on the deployment and in Slack.
// blocked names the classes whose workspace policy stopped the build; it is
// empty when nothing stopped it, which still leaves findings to report when
// the workspace only warns about them.
func Summary(findings []domain.ScanFinding, blocked []domain.ScanClass) string {
	blocking := map[domain.ScanClass]bool{}
	for _, c := range blocked {
		blocking[c] = true
	}
	var block, warned []domain.ScanFinding
	for _, f := range findings {
		if blocking[domain.ClassOf(f)] {
			block = append(block, f)
		} else {
			warned = append(warned, f)
		}
	}
	warnedNote := ""
	if len(warned) > 0 {
		was := "is"
		if len(warned) > 1 {
			was = "are"
		}
		warnedNote = fmt.Sprintf(" %s %s reported below without stopping the deployment, which is what this workspace's scan policy asks for.", countOf(len(warned), "finding"), was)
	}
	if len(blocked) == 0 {
		if len(warned) == 0 {
			return ""
		}
		return strings.TrimSpace("Security scan passed." + warnedNote)
	}
	if len(block) == 0 {
		return "The build stopped at the security scan or the image push, and no findings could be read back (builds from before findings were recorded, or a push failure). The Build log panel below has the scan table and the push output."
	}
	var secrets, deps, os int
	for _, f := range block {
		switch {
		case f.Kind == "secret":
			secrets++
		case f.Class == "os-pkgs":
			os++
		default:
			deps++
		}
	}
	var parts []string
	if secrets > 0 {
		parts = append(parts, countOf(secrets, "secret")+" in the app's files")
	}
	if deps > 0 {
		parts = append(parts, countOf(deps, "known vulnerability")+" in the app's dependencies with a fix available")
	}
	if os > 0 {
		parts = append(parts, countOf(os, "known vulnerability")+" in the base image's system packages")
	}
	s := "The security scan blocked this build: " + joinNatural(parts) + "."
	if deps > 0 || os > 0 {
		s += " Each one below says what to update."
	}
	s += warnedNote
	s += " A workspace admin can deploy this commit anyway from the deployment."
	return s
}

// Advice says, for one finding, what to do next in the words of the
// ecosystem it came from. It never assumes the reader knows what a CVE is.
func Advice(f domain.ScanFinding) string {
	if f.Kind == "secret" {
		where := f.Path
		if f.Line > 0 {
			where = fmt.Sprintf("%s (line %d)", f.Path, f.Line)
		}
		return fmt.Sprintf("%s is checked into %s. Remove it from the repository, rotate it, and put the value under Settings → Variables instead; the app reads it as an environment variable.", withArticle(f.Title, "A secret"), where)
	}
	fix := pickFix(f.Installed, f.Fixed)
	pkg := f.Package
	switch {
	case f.Class == "os-pkgs":
		return fmt.Sprintf("%s is a system package in the base image, not part of your code. Deploying again usually picks up a newer base image with the fix; until it does, a workspace admin can deploy this commit anyway from the deployment.", pkg)
	case f.Type == "node-pkg" || strings.HasSuffix(f.Path, "package-lock.json") || strings.HasSuffix(f.Path, "package.json") || strings.HasSuffix(f.Path, "yarn.lock") || strings.HasSuffix(f.Path, "pnpm-lock.yaml"):
		if fix == "" {
			return fmt.Sprintf("Update %s to a version without this problem. If it is not in your package.json directly, another package brought it in.", pkg)
		}
		return fmt.Sprintf("Update %s to %s: run `npm install %s@%s` and push. If %s is not in your package.json, another package brought it in; add `\"overrides\": { \"%s\": \"^%s\" }` to package.json, run `npm install`, and push.", pkg, orLater(fix), pkg, fix, pkg, pkg, fix)
	case f.Type == "gomod" || f.Type == "gobinary" || strings.HasSuffix(f.Path, "go.mod"):
		if fix == "" {
			return fmt.Sprintf("Update %s to a version without this problem and run `go mod tidy`.", pkg)
		}
		return fmt.Sprintf("Update %s to %s: run `go get %s@v%s` then `go mod tidy`, and push.", pkg, fix, pkg, strings.TrimPrefix(fix, "v"))
	case f.Type == "python-pkg" || strings.HasSuffix(f.Path, "requirements.txt") || strings.HasSuffix(f.Path, "poetry.lock") || strings.HasSuffix(f.Path, "Pipfile.lock"):
		return fmt.Sprintf("Update %s to %s in requirements.txt (or pyproject.toml), reinstall, and push.", pkg, orLater(fix))
	case f.Type == "gemspec" || f.Type == "bundler" || strings.HasSuffix(f.Path, "Gemfile.lock"):
		return fmt.Sprintf("Update %s to %s: run `bundle update %s` and push.", pkg, orLater(fix), pkg)
	case f.Type == "composer" || strings.HasSuffix(f.Path, "composer.lock"):
		return fmt.Sprintf("Update %s to %s: run `composer update %s` and push.", pkg, orLater(fix), pkg)
	case f.Type == "jar" || f.Type == "pom" || f.Type == "gradle":
		return fmt.Sprintf("Update %s to %s in your build file and push.", pkg, orLater(fix))
	case f.Type == "cargo":
		return fmt.Sprintf("Update %s to %s: run `cargo update -p %s` and push.", pkg, orLater(fix), pkg)
	}
	if fix == "" {
		return fmt.Sprintf("Update %s to a version without this problem and push.", pkg)
	}
	return fmt.Sprintf("Update %s to %s and push.", pkg, orLater(fix))
}

// pickFix chooses one version out of Trivy's "8.4.31, 7.0.36" list: the one
// on the same major as what is installed, else the first.
func pickFix(installed, fixed string) string {
	var versions []string
	for _, v := range strings.Split(fixed, ",") {
		if v = strings.TrimSpace(v); v != "" {
			versions = append(versions, v)
		}
	}
	if len(versions) == 0 {
		return ""
	}
	if major := majorOf(installed); major != "" {
		for _, v := range versions {
			if majorOf(v) == major {
				return v
			}
		}
	}
	return versions[0]
}

func majorOf(v string) string {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, ".-+"); i > 0 {
		return v[:i]
	}
	return v
}

func orLater(fix string) string {
	if fix == "" {
		return "a fixed version"
	}
	return fix + " or later"
}

// withArticle prefixes a scanner's title ("AWS Access Key ID") with "A" or
// "An", leaving its capitalization alone.
func withArticle(title, fallback string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return fallback
	}
	if strings.ContainsRune("AEIOUaeiou", rune(title[0])) {
		return "An " + title
	}
	return "A " + title
}

func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	plural := noun + "s"
	if strings.HasSuffix(noun, "y") {
		plural = noun[:len(noun)-1] + "ies"
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func joinNatural(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " and " + parts[1]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + ", and " + parts[len(parts)-1]
}
