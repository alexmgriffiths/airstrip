package scan

import (
	"strings"
	"testing"

	"runway/api/internal/domain"
)

const sampleLog = `
[Installing node modules] Running npm ci
== trivy: gate (HIGH/CRITICAL in app code, app dependencies, or OS packages fail the build) ==
RUNWAY_FINDING {"kind":"vuln","id":"CVE-2023-44270","package":"postcss","path":"workspace/node_modules/postcss/package.json","type":"node-pkg","class":"lang-pkgs","installed":"8.4.31","fixed":"8.4.31, 7.0.36","severity":"HIGH","title":"PostCSS: Improper input validation","url":"https://avd.aquasec.com/nvd/cve-2023-44270","line":0,"allowed":false}
RUNWAY_FINDING {"kind":"vuln","id":"CVE-2026-1111","package":"libssl3t64","path":"heroku/run:24 (ubuntu 24.04)","type":"ubuntu","class":"os-pkgs","installed":"3.0.13-0ubuntu3.4","fixed":"3.0.13-0ubuntu3.5","severity":"HIGH","title":"openssl","url":"","line":0,"allowed":true}
RUNWAY_FINDING {"kind":"secret","id":"aws-access-key-id","package":"","path":"workspace/.env","type":"secret","class":"secret","installed":"","fixed":"","severity":"CRITICAL","title":"AWS Access Key ID","url":"","line":3,"allowed":false}
RUNWAY_FINDING {"kind":"vuln","id":"GHSA-xxxx-yyyy-zzzz","package":"next","path":"workspace/node_modules/next/package.json","type":"node-pkg","class":"lang-pkgs","installed":"15.0.0","fixed":"15.2.3","severity":"CRITICAL","title":"Next.js auth bypass","url":"","line":0,"allowed":false}
RUNWAY_SCAN {"total":4,"blocked":3,"allowed":1}
security scan blocked the build: 3 finding(s) need a fix (or an admin's allow)
`

func TestParseOrdersBlockingCriticalFirst(t *testing.T) {
	findings, verdict := Parse(strings.Split(sampleLog, "\n"))
	if verdict == nil || verdict.Blocked != 3 || verdict.Total != 4 || verdict.Allowed != 1 {
		t.Fatalf("verdict: %+v", verdict)
	}
	if len(findings) != 4 {
		t.Fatalf("findings: %d", len(findings))
	}
	if findings[0].Severity != "CRITICAL" || findings[0].Allowed {
		t.Fatalf("first should be a blocking critical: %+v", findings[0])
	}
	if !findings[3].Allowed {
		t.Fatalf("allowed finding should sort last: %+v", findings[3])
	}
}

func TestParseWithoutVerdict(t *testing.T) {
	findings, verdict := Parse([]string{"docker build failed", "RUNWAY_FINDING not json"})
	if verdict != nil || len(findings) != 0 {
		t.Fatalf("expected nothing: %v %v", findings, verdict)
	}
}

func TestSummaryWording(t *testing.T) {
	findings, _ := Parse(strings.Split(sampleLog, "\n"))
	s := Summary(findings, true)
	for _, want := range []string{"blocked this build", "1 secret in the app's files", "2 known vulnerabilities in the app's dependencies", "1 other finding allowed"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary %q should contain %q", s, want)
		}
	}
	if got := Summary(nil, true); !strings.Contains(got, "Build log panel below") {
		t.Errorf("no findings but blocked: %q", got)
	}
	if got := Summary(nil, false); got != "" {
		t.Errorf("clean scan should have no summary, got %q", got)
	}
	allowedOnly := []domain.ScanFinding{{Kind: "vuln", ID: "CVE-1", Allowed: true}}
	if got := Summary(allowedOnly, false); !strings.Contains(got, "passed") || !strings.Contains(got, "1 finding allowed") {
		t.Errorf("allowed-only summary: %q", got)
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
		"CVE-2026-1111":       {"Allowed by an admin", "3.0.13-0ubuntu3.5"},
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
	if got := Advice(osFinding); !strings.Contains(got, "system package in the base image") || !strings.Contains(got, "an admin can allow CVE-2026-1") {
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

func TestAllowEnv(t *testing.T) {
	got := AllowEnv([]domain.ScanAllow{{ID: "CVE-1"}, {ID: "GHSA-a"}})
	if got != "CVE-1 GHSA-a" {
		t.Errorf("got %q", got)
	}
}
