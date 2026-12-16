package domain

import (
	"strings"
	"testing"
)

func TestValidAppName(t *testing.T) {
	ReserveName("airstrip") // what main does with PLATFORM_NAME at boot
	good := []string{"abc", "my-app", "app1", "a-1-b"}
	bad := []string{"ab", "-abc", "abc-", "Abc", "a_b", "airstrip", "api", "www", "this-name-is-way-too-long-to-be-a-valid-dns-label-x"}
	for _, n := range good {
		if err := ValidAppName(n); err != nil {
			t.Errorf("%q should be valid: %v", n, err)
		}
	}
	for _, n := range bad {
		if err := ValidAppName(n); err == nil {
			t.Errorf("%q should be invalid", n)
		}
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"My Cool App":     "my-cool-app",
		"acme/Landing":    "acme-landing",
		"--weird__name--": "weird-name",
		"ab":              "ab-app",
		"UPPER":           "upper",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
		if got := Slugify(in); ValidAppName(got) != nil {
			t.Errorf("Slugify(%q) = %q is not a valid app name", in, got)
		}
	}
}

func TestValidateSizing(t *testing.T) {
	ok := [][3]int{{256, 512, 1}, {256, 1024, 2}, {512, 1024, 0}, {1024, 2048, 1}}
	bad := [][3]int{{128, 512, 1}, {256, 4096, 1}, {512, 512, 1}, {256, 512, 3}, {256, 768, 1}}
	for _, c := range ok {
		if err := ValidateSizing(TierStandard, c[0], c[1], c[2]); err != nil {
			t.Errorf("%v should be valid: %v", c, err)
		}
	}
	for _, c := range bad {
		if err := ValidateSizing(TierStandard, c[0], c[1], c[2]); err == nil {
			t.Errorf("%v should be invalid", c)
		}
	}
}

func TestDeploymentStatus(t *testing.T) {
	d := Deployment{BuildStatus: PhasePending, RolloutStatus: PhasePending}
	if d.Status() != StatusQueued {
		t.Fatal("queued")
	}
	d.BuildStatus = PhaseRunning
	if d.Status() != StatusBuilding {
		t.Fatal("building")
	}
	d.BuildStatus, d.RolloutStatus = PhaseSucceeded, PhaseRunning
	if d.Status() != StatusDeploying {
		t.Fatal("deploying")
	}
	d.RolloutStatus = PhaseSucceeded
	if d.Status() != StatusLive {
		t.Fatal("live")
	}
	d.Superseded = true
	if d.Status() != StatusSuperseded {
		t.Fatal("superseded")
	}
	d.RolloutStatus = PhaseFailed
	if d.Status() != StatusFailed {
		t.Fatal("failed")
	}
}

func TestValidEnvKey(t *testing.T) {
	if err := ValidEnvKey("API_KEY"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"api_key", "1ABC", "PORT", "DATABASE_URL", ""} {
		if err := ValidEnvKey(k); err == nil {
			t.Errorf("%q should be rejected", k)
		}
	}
}

func TestNewAppSlug(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		slug := NewAppSlug("api")
		if len(slug) != len("api-")+4 || !strings.HasPrefix(slug, "api-") || !appNameRe.MatchString(slug) {
			t.Fatalf("slug %q", slug)
		}
		seen[slug] = true
	}
	if len(seen) < 40 {
		t.Fatalf("slugs are not random enough: %d distinct of 50", len(seen))
	}
	long := strings.Repeat("a", 39) + "b"
	if slug := NewAppSlug(long); len(slug) != 40 || !appNameRe.MatchString(slug) {
		t.Fatalf("long name slug %q (%d)", slug, len(slug))
	}
	trailing := strings.Repeat("a", 34) + "-" + strings.Repeat("b", 5)
	if slug := NewAppSlug(trailing); strings.Contains(slug, "--") || !appNameRe.MatchString(slug) {
		t.Fatalf("slug with a dash at the cut: %q", slug)
	}
}

func TestWorkspaceSlug(t *testing.T) {
	cases := map[string]string{
		"Alice":         "alice",
		"Acme Corp":     "acme-corp",
		"x":             "x",
		"":              "workspace",
		"--":            "workspace",
		"octo-cat_2024": "octo-cat-2024",
	}
	for in, want := range cases {
		if got := WorkspaceSlug(in); got != want {
			t.Errorf("WorkspaceSlug(%q) = %q, want %q", in, got, want)
		}
	}
	if err := ValidWorkspaceName(" "); err == nil {
		t.Error("blank workspace name accepted")
	}
	if err := ValidEmail("nope"); err == nil {
		t.Error("bad email accepted")
	}
	if err := ValidEmail("a@b.co"); err != nil {
		t.Error(err)
	}
}
