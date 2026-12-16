package stacktemplate

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func checkedTemplate(t *testing.T, raw string) map[string]any {
	t.Helper()
	var template map[string]any
	if err := json.Unmarshal([]byte(raw), &template); err != nil {
		t.Fatal(err)
	}
	resources := template["Resources"].(map[string]any)
	var walk func(any)
	check := func(name string) {
		if !strings.HasPrefix(name, "AWS::") && resources[name] == nil {
			t.Errorf("unresolved resource reference %s", name)
		}
	}
	walk = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			if name, ok := v["Ref"].(string); ok {
				check(name)
			}
			if parts, ok := v["Fn::GetAtt"].([]any); ok {
				check(fmt.Sprint(parts[0]))
			}
			if name, ok := v["DependsOn"].(string); ok {
				check(name)
			}
			for _, item := range v {
				walk(item)
			}
		case []any:
			for _, item := range v {
				walk(item)
			}
		}
	}
	walk(template)
	return resources
}

func TestGenerationSeparatesComputeFromStableResources(t *testing.T) {
	s := spec()
	s.HasStorage = true
	s.RequireAuth = true
	s.OIDCIssuer = "https://issuer.example"
	s.OIDCClientID = "client"
	s.OIDCClientSecretArn = "arn:secret"
	s.Jobs = []Job{{Name: "nightly", Schedule: "rate(1 day)", Enabled: true}}
	old, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	s.Generation = "replacement"
	candidate, err := Candidate(s, 49999)
	if err != nil {
		t.Fatal(err)
	}
	resources := checkedTemplate(t, candidate)
	if resources["Bucket"] != nil || resources["JobRole"] != nil {
		t.Fatal("candidate owns stable resources")
	}
	for _, resource := range resources {
		if resource.(map[string]any)["Type"] == "AWS::Scheduler::Schedule" {
			t.Fatal("candidate can run production jobs before publication")
		}
	}
	privateRule, _ := json.Marshal(resources["ListenerRule"])
	if strings.Contains(string(privateRule), s.Hostname) {
		t.Fatal("candidate changes public routing")
	}
	if !strings.Contains(string(privateRule), "authenticate-oidc") {
		t.Fatal("candidate rule bypasses the app's authentication")
	}
	if !strings.Contains(candidate, BucketName(s.Platform, s.AppSlug, s.AccountID)) || !strings.Contains(candidate, s.SSMParamPrefix) {
		t.Fatal("tenant data identity changed")
	}
	outputs := map[string]string{"TargetGroupArn": "arn:target:new", "TaskDefinitionArn": "arn:task:new:1", "TaskRoleArn": "arn:role:task", "ExecutionRoleArn": "arn:role:execution", "SecurityGroupId": "sg-new"}
	published, err := Shared(s, outputs, old, true)
	if err != nil {
		t.Fatal(err)
	}
	resources = checkedTemplate(t, published)
	if resources["Service"] == nil || resources["Bucket"] == nil {
		t.Fatal("publication removed old serving compute or storage")
	}
	listener, _ := json.Marshal(resources["ListenerRule"])
	if !strings.Contains(string(listener), outputs["TargetGroupArn"]) {
		t.Fatal("public route did not select healthy candidate")
	}
	trimmed, err := Shared(s, outputs, "", false)
	if err != nil {
		t.Fatal(err)
	}
	resources = checkedTemplate(t, trimmed)
	if resources["Service"] != nil || resources["Bucket"] == nil || resources["JobRole"] == nil {
		t.Fatal("trim must retain only shared data, route and jobs")
	}
	if strings.Contains(trimmed, "arn:aws:ecs:us-east-1:123456789012:task-definition/airstrip-app-demo:*") {
		t.Fatal("job role still authorizes legacy task family")
	}
}

func TestGenerationServerlessReferencesAndNames(t *testing.T) {
	for _, adapter := range []string{"opennext", "standalone"} {
		s := spec()
		s.Runtime = "serverless"
		s.Generation = strings.Repeat("a", 32)
		s.AppSlug = strings.Repeat("b", 40)
		s.Tier = "reliable"
		s.HasStorage = true
		s.Serverless = Serverless{SitesBucket: "sites", ArtifactKey: "artifact", Adapter: adapter, Warmer: true}
		raw, err := Candidate(s, 0)
		if err != nil {
			t.Fatal(err)
		}
		checkedTemplate(t, raw)
		if len(ResourceSlug(s.AppSlug, s.Generation)) > 21 || ResourceSlug(s.AppSlug, "a") == ResourceSlug(s.AppSlug, "b") {
			t.Fatal("generation names collide or exceed budget")
		}
		root, err := Shared(s, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		resources := checkedTemplate(t, root)
		if len(resources) != 1 || resources["Bucket"] == nil {
			t.Fatal("serverless root should own only storage")
		}
	}
}
