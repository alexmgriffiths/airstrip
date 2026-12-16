package stacktemplate

import (
	"encoding/json"
	"strings"
	"testing"

	"airstrip/api/internal/domain"
)

func serverlessSpec() Spec {
	s := spec()
	s.Runtime = domain.RuntimeServerless
	s.Serverless = Serverless{SitesBucket: "airstrip-sandbox-sites", ArtifactKey: "demo/abc123", Adapter: "opennext", OriginSecretArn: "arn:aws:secretsmanager:us-east-1:123456789012:secret:airstrip/origin-abc", ReservedConcurrency: 10, ConfigVersion: "0"}
	return s
}

// A serverless app's stack holds the adapter's functions and what ISR
// needs around them; nothing of the container shape.
func TestRenderServerlessShape(t *testing.T) {
	s := serverlessSpec()
	s.HasDatabase = true
	s.CABundlePath = "/var/task/.platform/rds-global-bundle.pem"
	if err := Validate(s); err != nil {
		t.Fatal(err)
	}
	out, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	var tmpl struct {
		Resources map[string]struct {
			Type       string         `json:"Type"`
			Properties map[string]any `json:"Properties"`
		} `json:"Resources"`
		Outputs map[string]any `json:"Outputs"`
	}
	if err := json.Unmarshal([]byte(out), &tmpl); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FunctionRole", "SecurityGroup", "ServerFunction", "ServerUrl", "ServerUrlPermission", "ImageFunction", "ImageUrl", "RevalidationQueue", "RevalidationFunction", "RevalidationSource", "TagTable", "DbIngress", "LogGroupServer"} {
		if _, ok := tmpl.Resources[want]; !ok {
			t.Errorf("missing resource %s", want)
		}
	}
	for _, none := range []string{"TaskDefinition", "Service", "TargetGroup", "ListenerRule", "WarmerFunction"} {
		if _, ok := tmpl.Resources[none]; ok {
			t.Errorf("unexpected resource %s", none)
		}
	}
	fn := tmpl.Resources["ServerFunction"].Properties
	if fn["Runtime"] != "nodejs22.x" || fn["Handler"] != "platform.handler" || fn["MemorySize"].(float64) != 1024 || fn["ReservedConcurrentExecutions"].(float64) != 10 {
		t.Fatalf("server function: %+v", fn)
	}
	for _, name := range []string{"Server", "Image"} {
		permission := tmpl.Resources[name+"InvokePermission"].Properties
		if permission["Action"] != "lambda:InvokeFunction" || permission["InvokedViaFunctionUrl"] != true {
			t.Errorf("%s invocation permission: %+v", name, permission)
		}
		if tmpl.Resources[name+"UrlPermission"].Properties["Action"] != "lambda:InvokeFunctionUrl" {
			t.Errorf("%s URL permission missing", name)
		}
	}
	if strings.Contains(out, "secretsmanager:GetSecretValue") || strings.Contains(out, s.Serverless.OriginSecretArn) {
		t.Fatal("tenant can access the shared origin secret")
	}
	// Both URLs stream: the platform wrapper is a streaming handler.
	for _, u := range []string{"ServerUrl", "ImageUrl"} {
		if mode := tmpl.Resources[u].Properties["InvokeMode"]; mode != "RESPONSE_STREAM" {
			t.Errorf("%s invoke mode: %v", u, mode)
		}
	}
	// The revalidation function seeds the tag table, so it knows the table.
	renv := tmpl.Resources["RevalidationFunction"].Properties["Environment"].(map[string]any)["Variables"].(map[string]any)
	if renv["CACHE_DYNAMO_TABLE"] != "airstrip-app-demo-tags" {
		t.Errorf("revalidation env: %+v", renv)
	}
	code := fn["Code"].(map[string]any)
	if code["S3Bucket"] != "airstrip-sandbox-sites" || code["S3Key"] != "demo/abc123/functions/server.zip" {
		t.Fatalf("code: %+v", code)
	}
	env := fn["Environment"].(map[string]any)["Variables"].(map[string]any)
	for _, k := range []string{"AIRSTRIP_APP", "AIRSTRIP_URL", "PLATFORM_SSM_PREFIX", "PLATFORM_ORIGIN_SECRET_ARN", "CACHE_BUCKET_NAME", "CACHE_DYNAMO_TABLE", "REVALIDATION_QUEUE_URL", "NODE_EXTRA_CA_CERTS", "NODE_OPTIONS"} {
		if _, ok := env[k]; !ok {
			t.Errorf("missing env %s", k)
		}
	}
	if tmpl.Resources["ServerUrl"].Properties["InvokeMode"] != "RESPONSE_STREAM" || tmpl.Resources["ServerUrl"].Properties["AuthType"] != "NONE" {
		t.Fatalf("url: %+v", tmpl.Resources["ServerUrl"].Properties)
	}
	if _, ok := tmpl.Outputs["ServerUrl"]; !ok {
		t.Error("missing ServerUrl output")
	}
	if strings.Contains(out, "\"Image\":") {
		t.Error("a serverless template must not carry a container image")
	}
}

// Nitro has no image or revalidation function; the reliable tier adds a warmer.
func TestRenderServerlessVariants(t *testing.T) {
	s := serverlessSpec()
	s.Serverless.Adapter = "nitro"
	s.Serverless.Warmer = true
	out, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, none := range []string{"ImageFunction", "RevalidationQueue", "TagTable"} {
		if strings.Contains(out, `"`+none+`"`) {
			t.Errorf("nitro must not render %s", none)
		}
	}
	for _, want := range []string{"WarmerFunction", "WarmerSchedule", "WarmerRole"} {
		if !strings.Contains(out, `"`+want+`"`) {
			t.Errorf("reliable must render %s", want)
		}
	}
}

// The shape hash ignores the artifact and the image: a deploy of new code
// into the same shape skips CloudFormation.
func TestShapeHashIgnoresCode(t *testing.T) {
	a := serverlessSpec()
	b := serverlessSpec()
	b.Serverless.ArtifactKey = "demo/def456"
	if ShapeHash(a) != ShapeHash(b) {
		t.Fatal("artifact must not change the shape")
	}
	b.HasDatabase = true
	if ShapeHash(a) == ShapeHash(b) {
		t.Fatal("a database changes the shape")
	}
	c := spec()
	d := spec()
	d.ImageURI = "other@sha256:def"
	if ShapeHash(c) != ShapeHash(d) {
		t.Fatal("image must not change a container's shape")
	}
	d.Replicas = 2
	if ShapeHash(c) == ShapeHash(d) {
		t.Fatal("replicas change the shape")
	}
}

// Serverless validation asks for the sites bucket and the adapter, not
// the load balancer.
func TestValidateServerless(t *testing.T) {
	s := serverlessSpec()
	s.ListenerArn, s.AlbSgID, s.ClusterName, s.ImageURI, s.RulePriority = "", "", "", "", 0
	if err := Validate(s); err != nil {
		t.Fatal(err)
	}
	s.Serverless.SitesBucket = ""
	if err := Validate(s); err == nil || !strings.Contains(err.Error(), "SitesBucket") {
		t.Fatalf("want SitesBucket missing, got %v", err)
	}
}

// The reliable tier's warmer is the platform's own, so a Nuxt app gets one
// too; it is the same function shape for every adapter.
func TestRenderServerlessWarmerForEveryAdapter(t *testing.T) {
	for _, adapter := range []string{"opennext", "nitro"} {
		s := serverlessSpec()
		s.Serverless.Adapter = adapter
		s.Serverless.Warmer = true
		out, err := Render(s)
		if err != nil {
			t.Fatal(err)
		}
		var tmpl struct {
			Resources map[string]struct {
				Properties map[string]any `json:"Properties"`
			} `json:"Resources"`
		}
		if err := json.Unmarshal([]byte(out), &tmpl); err != nil {
			t.Fatal(err)
		}
		w, ok := tmpl.Resources["WarmerFunction"]
		if !ok {
			t.Fatalf("%s: no warmer", adapter)
		}
		if w.Properties["Code"].(map[string]any)["S3Key"] != "demo/abc123/functions/warmer.zip" {
			t.Fatalf("%s: warmer code: %+v", adapter, w.Properties["Code"])
		}
		env := w.Properties["Environment"].(map[string]any)["Variables"].(map[string]any)
		if env["FUNCTION_NAME"] != "airstrip-app-demo-server" || env["CONCURRENCY"] != "1" {
			t.Fatalf("%s: warmer env: %+v", adapter, env)
		}
		if _, ok := tmpl.Resources["WarmerSchedule"]; !ok {
			t.Fatalf("%s: no schedule", adapter)
		}
	}
}
