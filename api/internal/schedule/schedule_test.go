package schedule

import (
	"errors"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := []struct{ in, expr, text string }{
		{"every 15 minutes", "rate(15 minutes)", "every 15 minutes"},
		{"every hour", "rate(1 hour)", "every hour"},
		{"rate(2 days)", "rate(2 days)", "every 2 days"},
		{"0 9 * * *", "cron(0 9 * * ? *)", "every day at 09:00 UTC"},
		{"30 6 * * 1-5", "cron(30 6 ? * MON-FRI *)", "every weekday at 06:30 UTC"},
		{"0 8 * * 1", "cron(0 8 ? * MON *)", "every Monday at 08:00 UTC"},
		{"0 8 * * 0,6", "cron(0 8 ? * SUN,SAT *)", "every weekend day at 08:00 UTC"},
		{"15 * * * *", "cron(15 * * * ? *)", "every hour at :15"},
		{"*/10 * * * *", "cron(*/10 * * * ? *)", "every 10 minutes"},
		{"0 */6 * * *", "cron(0 */6 * * ? *)", "every 6 hours at :00"},
		{"0 2 1 * *", "cron(0 2 1 * ? *)", "on the 1st of every month at 02:00 UTC"},
		{"cron(0 9 ? * MON-FRI *)", "cron(0 9 ? * MON-FRI *)", "every weekday at 09:00 UTC"},
		{"0 9 * 6 *", "cron(0 9 * 6 ? *)", "cron(0 9 * 6 ? *)"},
	}
	for _, c := range cases {
		got, err := Normalize(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if got.Expression != c.expr || got.Text != c.text {
			t.Errorf("%q: got %q / %q, want %q / %q", c.in, got.Expression, got.Text, c.expr, c.text)
		}
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, in := range []string{"", "every 2 minutes", "0 9 1 * 1", "banana", "60 9 * * *", "cron(0 9 * * * *)", "0 9 * * 8;"} {
		_, err := Normalize(in)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: expected ErrInvalid, got %v", in, err)
		}
	}
}

// The sentence forms the platform itself prints are accepted as input.
func TestNormalizeTimeOfDayPhrases(t *testing.T) {
	cases := map[string]string{
		"every day at 02:00":         "cron(0 2 * * ? *)",
		"every weekday at 06:30":     "cron(30 6 ? * MON-FRI *)",
		"every weekday at 09:00 UTC": "cron(0 9 ? * MON-FRI *)",
		"every monday at 9":          "cron(0 9 ? * MON *)",
		"Every Weekend at 10:15":     "cron(15 10 ? * SUN,SAT *)",
	}
	for in, want := range cases {
		n, err := Normalize(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if n.Expression != want {
			t.Errorf("%q: got %q, want %q", in, n.Expression, want)
		}
	}
	if _, err := Normalize("every day at 25:00"); err == nil {
		t.Error("25:00 must be rejected")
	}
}
