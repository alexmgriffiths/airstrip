package domain

import "testing"

func rules(ps ...string) []AllowRule {
	out := make([]AllowRule, 0, len(ps))
	for _, p := range ps {
		out = append(out, AllowRule{Pattern: p})
	}
	return out
}

func TestRepoAllowed(t *testing.T) {
	cases := []struct {
		repo  string
		rules []AllowRule
		want  bool
	}{
		{"fufild/sandbox-landing", rules("sandbox-*"), true},
		{"fufild/Sandbox-Landing", rules("sandbox-*"), true},
		{"fufild/landing", rules("sandbox-*"), false},
		{"fufild/landing", rules("landing"), true},
		{"fufild/landing-v2", rules("landing"), false},
		{"fufild/bff", rules("fufild/bff"), true},
		{"other/bff", rules("fufild/bff"), false},
		{"fufild/anything", rules("*"), true},
		{"fufild/anything", nil, false},
		{"fufild/x", rules("sandbox-*", "x"), true},
	}
	for _, c := range cases {
		if got := RepoAllowed(c.repo, c.rules); got != c.want {
			t.Errorf("RepoAllowed(%q, %v) = %v, want %v", c.repo, c.rules, got, c.want)
		}
	}
}

func TestValidAllowPattern(t *testing.T) {
	for _, ok := range []string{"sandbox-*", "landing", "fufild/bff", "*", "demo-?"} {
		if err := ValidAllowPattern(ok); err != nil {
			t.Errorf("%q should be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "  ", "a b", "[abc"} {
		if err := ValidAllowPattern(bad); err == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
}
