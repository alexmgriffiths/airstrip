package scan

import (
	"strings"
	"testing"

	"airstrip/api/internal/domain"
)

const sampleLog = `
[Installing node modules] Running npm ci
== trivy: gate (HIGH/CRITICAL in app code, app dependencies, or OS packages fail the build) ==
SCAN_FINDING {"kind":"vuln","id":"CVE-2023-44270","package":"postcss","path":"workspace/node_modules/postcss/package.json","type":"node-pkg","class":"lang-pkgs","installed":"8.4.31","fixed":"8.4.31, 7.0.36","severity":"HIGH","title":"PostCSS: Improper input validation","url":"https://avd.aquasec.com/nvd/cve-2023-44270","line":0}
SCAN_FINDING {"kind":"vuln","id":"CVE-2026-1111","package":"libssl3t64","path":"heroku/run:24 (ubuntu 24.04)","type":"ubuntu","class":"os-pkgs","installed":"3.0.13-0ubuntu3.4","fixed":"3.0.13-0ubuntu3.5","severity":"HIGH","title":"openssl","url":"","line":0}
SCAN_FINDING {"kind":"secret","id":"aws-access-key-id","package":"","path":"workspace/.env","type":"secret","class":"secret","installed":"","fixed":"","severity":"CRITICAL","title":"AWS Access Key ID","url":"","line":3}
SCAN_FINDING {"kind":"vuln","id":"GHSA-xxxx-yyyy-zzzz","package":"next","path":"workspace/node_modules/next/package.json","type":"node-pkg","class":"lang-pkgs","installed":"15.0.0","fixed":"15.2.3","severity":"CRITICAL","title":"Next.js auth bypass","url":"","line":0}
SCAN_VERDICT {"total":4,"vulnerabilities":3,"secrets":1,"blocking":["secrets","vulnerabilities"]}
security scan stopped the build: secrets=1/block vulnerabilities=3/block
`

func TestParseOrdersCriticalFirst(t *testing.T) {
	findings, verdict := Parse(strings.Split(sampleLog, "\n"))
	if verdict == nil || verdict.Total != 4 || verdict.Vulnerabilities != 3 || verdict.Secrets != 1 {
		t.Fatalf("verdict: %+v", verdict)
	}
	if len(findings) != 4 {
		t.Fatalf("findings: %d", len(findings))
	}
	if findings[0].Severity != "CRITICAL" || findings[1].Severity != "CRITICAL" {
		t.Fatalf("criticals should sort first: %+v", findings)
	}
	if findings[3].Severity != "HIGH" {
		t.Fatalf("highs should sort last: %+v", findings[3])
	}
}

func TestParseWithoutVerdict(t *testing.T) {
	findings, verdict := Parse([]string{"docker build failed", "SCAN_FINDING not json"})
	if verdict != nil || len(findings) != 0 {
		t.Fatalf("expected nothing: %v %v", findings, verdict)
	}
}

func TestSummaryWording(t *testing.T) {
	findings, verdict := Parse(strings.Split(sampleLog, "\n"))
	blocked := BlockedClasses(findings, verdict)
	if len(blocked) != 2 || blocked[0] != domain.ScanSecrets || blocked[1] != domain.ScanVulnerabilities {
		t.Fatalf("blocked classes: %v", blocked)
	}
	s := Summary(findings, blocked)
	for _, want := range []string{"blocked this build", "1 secret in the app's files", "2 known vulnerabilities in the app's dependencies", "1 known vulnerability in the base image's system packages", "workspace admin can deploy this commit anyway"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary %q should contain %q", s, want)
		}
	}
	// Only secrets block: the vulnerabilities are reported, not counted as
	// the reason, and the summary says so.
	onlySecrets := Summary(findings, []domain.ScanClass{domain.ScanSecrets})
	if !strings.Contains(onlySecrets, "blocked this build: 1 secret in the app's files.") {
		t.Errorf("secrets-only summary should name only the secret: %q", onlySecrets)
	}
	if !strings.Contains(onlySecrets, "3 findings are reported below without stopping the deployment") {
		t.Errorf("secrets-only summary should mention the warned findings: %q", onlySecrets)
	}
	// Nothing blocks: the deployment is live with its findings attached.
	warnAll := Summary(findings, nil)
	if !strings.Contains(warnAll, "Security scan passed.") || !strings.Contains(warnAll, "4 findings are reported below without stopping the deployment") {
		t.Errorf("warn-only summary: %q", warnAll)
	}
	if got := Summary(nil, []domain.ScanClass{domain.ScanSecrets}); !strings.Contains(got, "Build log panel below") {
		t.Errorf("no findings but blocked: %q", got)
	}
	if got := Summary(nil, nil); got != "" {
		t.Errorf("clean scan should have no summary, got %q", got)
	}
}

// A verdict from a build that started before per-workspace policies has no
// "blocking" key; whatever it found is what stopped the build.
func TestBlockedClassesFallsBackToTheFindings(t *testing.T) {
	findings := []domain.ScanFinding{
		{Kind: "vuln", ID: "CVE-1"},
		{Kind: "vuln", ID: "CVE-2"},
	}
	if got := BlockedClasses(findings, &Verdict{Total: 2, Blocked: 2}); len(got) != 1 || got[0] != domain.ScanVulnerabilities {
		t.Errorf("got %v", got)
	}
	if got := BlockedClasses(findings, &Verdict{Total: 2, Blocked: 0}); len(got) != 0 {
		t.Errorf("nothing blocked: %v", got)
	}
	if got := BlockedClasses(nil, nil); got != nil {
		t.Errorf("no verdict: %v", got)
	}
	// A newer verdict that blocked nothing is taken at its word even with
	// findings attached.
	if got := BlockedClasses(findings, &Verdict{Total: 2, Blocking: []domain.ScanClass{}}); len(got) != 0 {
		t.Errorf("warn policy: %v", got)
	}
}

func TestAdvicePerEcosystem(t *testing.T) {
	findings, _ := Parse(strings.Split(sampleLog, "\n"))
	byID := map[string]domain.ScanFinding{}
	for _, f := range findings {
		byID[f.ID] = f
	}
	cases := map[string][]string{
		"CVE-2023-44270":      {"npm install postcss@8.4.31", `"overrides": { "postcss": "^8.4.31" }`},
		"GHSA-xxxx-yyyy-zzzz": {"npm install next@15.2.3"},
		"CVE-2026-1111":       {"system package in the base image", "libssl3t64"},
		"aws-access-key-id":   {"workspace/.env (line 3)", "Settings → Variables", "An AWS Access Key ID is checked into"},
	}
	for id, wants := range cases {
		got := Advice(byID[id])
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s advice %q should contain %q", id, got, w)
			}
		}
	}
	goFinding := domain.ScanFinding{Kind: "vuln", ID: "CVE-2026-25681", Package: "golang.org/x/net", Type: "gomod", Class: "lang-pkgs", Installed: "v0.41.0", Fixed: "0.55.0"}
	if got := Advice(goFinding); !strings.Contains(got, "go get golang.org/x/net@v0.55.0") {
		t.Errorf("go advice: %q", got)
	}
	osFinding := domain.ScanFinding{Kind: "vuln", ID: "CVE-2026-1", Package: "zlib1g", Type: "debian", Class: "os-pkgs", Installed: "1", Fixed: "2"}
	if got := Advice(osFinding); !strings.Contains(got, "system package in the base image") || !strings.Contains(got, "deploy this commit anyway") {
		t.Errorf("os advice: %q", got)
	}
}

func TestPickFixPrefersInstalledMajor(t *testing.T) {
	if got := pickFix("7.0.30", "8.4.31, 7.0.36"); got != "7.0.36" {
		t.Errorf("got %q", got)
	}
	if got := pickFix("1.2.3", "2.0.0, 3.0.0"); got != "2.0.0" {
		t.Errorf("got %q", got)
	}
	if got := pickFix("1.2.3", ""); got != "" {
		t.Errorf("got %q", got)
	}
}
