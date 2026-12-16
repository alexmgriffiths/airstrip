package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestParseCustomDomain(t *testing.T) {
	const base = "airstrip.test"
	cases := []struct {
		in   string
		want string // "" means rejected
		why  string // substring of the error
	}{
		{"app.example.com", "app.example.com", ""},
		{"  App.Example.COM ", "app.example.com", ""},
		{"example.com", "example.com", ""},
		{"a-b.c1.io", "a-b.c1.io", ""},
		{"", "", "enter a domain"},
		{"example", "", "full hostname"},
		{"https://app.example.com", "", "without https://"},
		{"app.example.com/path", "", "without https://"},
		{"app.example.com.", "", "trailing dot"},
		{"*.example.com", "", "wildcards"},
		{"-bad.example.com", "", "dash"},
		{"bad-.example.com", "", "dash"},
		{"under_score.example.com", "", "letters, digits and dashes"},
		{"a..b", "", "letters, digits and dashes"},
		{"app.airstrip.test", "", "assigned by the platform"},
		{"AIRSTRIP.TEST", "", "assigned by the platform"},
		{"deep.er.airstrip.test", "", "assigned by the platform"},
		{"notairstrip.test", "notairstrip.test", ""},
		{strings.Repeat("a", 64) + ".com", "", "dashes"},
		{strings.Repeat("abcdefghij.", 24) + "com", "", "at most 253"},
	}
	for _, c := range cases {
		got, err := ParseCustomDomain(c.in, base)
		if c.want != "" {
			if err != nil || got != c.want {
				t.Errorf("%q: got %q, %v; want %q", c.in, got, err, c.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("%q: accepted as %q; want rejection (%s)", c.in, got, c.why)
			continue
		}
		if !errors.Is(err, ErrBadDomain) || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%q: error %q; want ErrBadDomain mentioning %q", c.in, err, c.why)
		}
	}
	// No base domain configured: only the shape is checked.
	if _, err := ParseCustomDomain("app.airstrip.test", ""); err != nil {
		t.Errorf("no base domain: %v", err)
	}
}
