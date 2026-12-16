package stacktemplate

import (
	"encoding/json"
	"strings"
	"testing"
)

// ruleHosts renders the spec and returns the listener rule's host-header values.
func ruleHosts(t *testing.T, s Spec) []string {
	t.Helper()
	out, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	var tmpl struct {
		Resources map[string]struct {
			Properties struct {
				Conditions []struct {
					Field            string `json:"Field"`
					HostHeaderConfig struct {
						Values []string `json:"Values"`
					} `json:"HostHeaderConfig"`
				} `json:"Conditions"`
			} `json:"Properties"`
		} `json:"Resources"`
	}
	if err := json.Unmarshal([]byte(out), &tmpl); err != nil {
		t.Fatal(err)
	}
	conds := tmpl.Resources["ListenerRule"].Properties.Conditions
	if len(conds) != 1 || conds[0].Field != "host-header" {
		t.Fatalf("conditions: %+v", conds)
	}
	return conds[0].HostHeaderConfig.Values
}

func TestExtraHosts(t *testing.T) {
	s := spec()
	if got := ruleHosts(t, s); len(got) != 1 || got[0] != "demo.airstrip.test" {
		t.Fatalf("no extra hosts: %v", got)
	}

	// Sorted, de-duplicated, platform host kept; rendering is deterministic.
	s.ExtraHosts = []string{"www.example.com", "app.example.com", "www.example.com", "demo.airstrip.test", ""}
	got := ruleHosts(t, s)
	want := []string{"app.example.com", "demo.airstrip.test", "www.example.com"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("hosts: %v, want %v", got, want)
	}
	if err := Validate(s); err != nil {
		t.Fatal(err)
	}
	a, _ := Render(s)
	s.ExtraHosts = []string{"app.example.com", "www.example.com"}
	b, _ := Render(s)
	if a != b {
		t.Fatal("render must not depend on ExtraHosts order or duplicates")
	}

	// Four custom domains fit the five-value quota; a fifth does not.
	s.ExtraHosts = []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}
	if err := Validate(s); err != nil {
		t.Fatalf("four custom domains: %v", err)
	}
	s.ExtraHosts = append(s.ExtraHosts, "e.example.com")
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "at most 5 hostnames") {
		t.Fatalf("five custom domains must fail validation, got %v", err)
	}
}
