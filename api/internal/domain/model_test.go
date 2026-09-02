package domain

import "testing"

func TestValidAppName(t *testing.T) {
	good := []string{"abc", "my-app", "app1", "a-1-b"}
	bad := []string{"ab", "-abc", "abc-", "Abc", "a_b", "runway", "api", "www", "this-name-is-way-too-long-to-be-a-valid-dns-label-x"}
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
		"fufild/Landing":  "fufild-landing",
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
		if err := ValidateSizing(c[0], c[1], c[2]); err != nil {
			t.Errorf("%v should be valid: %v", c, err)
		}
	}
	for _, c := range bad {
		if err := ValidateSizing(c[0], c[1], c[2]); err == nil {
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
