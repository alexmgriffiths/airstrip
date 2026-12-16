package stacktemplate

import (
	"encoding/json"
	"testing"
)

// capacityProviders reads the capacity provider of the service and of
// every job schedule out of a rendered template.
func capacityProviders(t *testing.T, out string) (service string, jobs []string) {
	t.Helper()
	var tmpl struct {
		Resources map[string]struct {
			Type       string         `json:"Type"`
			Properties map[string]any `json:"Properties"`
		} `json:"Resources"`
	}
	if err := json.Unmarshal([]byte(out), &tmpl); err != nil {
		t.Fatal(err)
	}
	first := func(v any) string {
		list, _ := v.([]any)
		if len(list) == 0 {
			return ""
		}
		m, _ := list[0].(map[string]any)
		s, _ := m["CapacityProvider"].(string)
		return s
	}
	service = first(tmpl.Resources["Service"].Properties["CapacityProviderStrategy"])
	for _, r := range tmpl.Resources {
		if r.Type != "AWS::Scheduler::Schedule" {
			continue
		}
		target, _ := r.Properties["Target"].(map[string]any)
		ecs, _ := target["EcsParameters"].(map[string]any)
		jobs = append(jobs, first(ecs["CapacityProviderStrategy"]))
	}
	return service, jobs
}

func TestRenderTier(t *testing.T) {
	// The default (no tier set) and standard both run on Spot; reliable on
	// on-demand Fargate. Jobs follow the app's tier.
	for _, c := range []struct{ tier, want string }{{"", CapacityFargateSpot}, {"standard", CapacityFargateSpot}, {"reliable", CapacityFargate}, {"anything-else", CapacityFargateSpot}} {
		s := spec()
		s.Tier = c.tier
		s.Jobs = []Job{{Name: "nightly", Schedule: "cron(0 2 * * ? *)", Enabled: true}}
		out, err := Render(s)
		if err != nil {
			t.Fatal(err)
		}
		service, jobs := capacityProviders(t, out)
		if service != c.want {
			t.Errorf("tier %q: service on %q, want %q", c.tier, service, c.want)
		}
		if len(jobs) != 1 || jobs[0] != c.want {
			t.Errorf("tier %q: jobs on %v, want %q", c.tier, jobs, c.want)
		}
	}
	// A different tier is a different template, so a tier change is a real
	// CloudFormation update rather than a restart.
	a, b := spec(), spec()
	b.Tier = "reliable"
	outA, _ := Render(a)
	outB, _ := Render(b)
	if outA == outB {
		t.Fatal("tier must change the template")
	}
}
