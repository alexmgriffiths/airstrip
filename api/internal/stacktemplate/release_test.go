package stacktemplate

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReleaseResourcesAreQualifiedAndIsolated(t *testing.T) {
	s := Spec{Platform: "airstrip", AppSlug: strings.Repeat("a", 40), Region: "us-east-1", AccountID: "123456789012", Serverless: Serverless{Adapter: "opennext"}}
	a, err := ReleaseResources(s, "rone", true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ReleaseResources(s, "rtwo", true)
	if err != nil {
		t.Fatal(err)
	}
	if a == b || !strings.Contains(a, "revalidation:rone") || !strings.Contains(a, "ReportBatchItemFailures") {
		t.Fatal("release mapping must be qualified")
	}
	var doc struct {
		Resources map[string]struct{ Properties map[string]any }
	}
	if err := json.Unmarshal([]byte(a), &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"RevalidationQueue", "DeadLetterQueue"} {
		name, ok := doc.Resources[key].Properties["QueueName"].(string)
		if !ok || len(name) > 80 || !strings.HasPrefix(name, "airstrip-app-") {
			t.Fatalf("invalid/scopeless queue %s: %q", key, name)
		}
	}
}
