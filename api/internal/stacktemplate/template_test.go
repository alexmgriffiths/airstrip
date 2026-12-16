package stacktemplate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func spec() Spec {
	return Spec{
		Platform: "airstrip", Stage: "sandbox", AppSlug: "demo", Hostname: "demo.airstrip.test",
		ImageURI: "123.dkr.ecr.us-east-1.amazonaws.com/airstrip/demo@sha256:abc",
		Port:     8080, HealthPath: "/healthz", CPU: 256, MemoryMB: 512, Replicas: 1,
		Region: "us-east-1", AccountID: "123456789012", VpcID: "vpc-1", SubnetIDs: []string{"subnet-a", "subnet-b"},
		ClusterName: "airstrip-sandbox", ListenerArn: "arn:listener", AlbSgID: "sg-alb", DbSgID: "sg-db",
		RulePriority: 100, SSMParamPrefix: "/airstrip/sandbox/apps/demo", SecretKeys: []string{"B_KEY", "A_KEY"},
	}
}

func TestRenderShape(t *testing.T) {
	t.Run("env prefix", func(t *testing.T) {
		if got := (Spec{Platform: "hangar"}).EnvPrefix(); got != "HANGAR" {
			t.Fatalf("EnvPrefix: %q", got)
		}
	})
	s := spec()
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
	}
	if err := json.Unmarshal([]byte(out), &tmpl); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"LogGroup", "SecurityGroup", "TaskRole", "ExecutionRole", "TaskDefinition", "TargetGroup", "ListenerRule", "Service"} {
		if _, ok := tmpl.Resources[want]; !ok {
			t.Errorf("missing resource %s", want)
		}
	}
	if _, ok := tmpl.Resources["DbIngress"]; ok {
		t.Error("DbIngress must not exist without HasDatabase")
	}

	// Task role carries no permissions at all.
	if _, ok := tmpl.Resources["TaskRole"].Properties["Policies"]; ok {
		t.Error("task role must have no inline policies")
	}
	if _, ok := tmpl.Resources["TaskRole"].Properties["ManagedPolicyArns"]; ok {
		t.Error("task role must have no managed policies")
	}

	// Secrets are sorted and reference the app prefix only.
	td := tmpl.Resources["TaskDefinition"].Properties["ContainerDefinitions"].([]any)[0].(map[string]any)
	secrets := td["Secrets"].([]any)
	if len(secrets) != 2 || secrets[0].(map[string]any)["Name"] != "A_KEY" {
		t.Errorf("secrets not sorted: %v", secrets)
	}
	if vf := secrets[0].(map[string]any)["ValueFrom"].(string); !strings.HasPrefix(vf, "arn:aws:ssm:us-east-1:123456789012:parameter/airstrip/sandbox/apps/demo/") {
		t.Errorf("secret ARN outside app prefix: %s", vf)
	}
	if !strings.Contains(out, `"AssignPublicIp": "DISABLED"`) {
		t.Error("tasks must not get public IPs")
	}
	if !strings.Contains(out, `"EnableExecuteCommand": false`) {
		t.Error("ECS exec must be off")
	}
}

func TestRenderDeterministic(t *testing.T) {
	a, _ := Render(spec())
	b, _ := Render(spec())
	if a != b {
		t.Fatal("render is not deterministic")
	}
}

func TestDbIngress(t *testing.T) {
	s := spec()
	s.HasDatabase = true
	out, _ := Render(s)
	if !strings.Contains(out, `"DbIngress"`) || !strings.Contains(out, `"GroupId": "sg-db"`) {
		t.Fatal("database ingress rule missing")
	}
}

func TestCacheSidecar(t *testing.T) {
	s := spec()
	s.HasCache = true
	out, _ := Render(s)
	if !strings.Contains(out, `"Name": "redis"`) || !strings.Contains(out, `redis://localhost:6379`) {
		t.Fatal("redis sidecar missing")
	}
	if strings.Contains(out, `"LaunchType"`) || !strings.Contains(out, `FARGATE_SPOT`) {
		t.Fatal("app tasks must run on Fargate Spot via capacity provider strategy")
	}
}

func TestRequireAuth(t *testing.T) {
	s := spec()
	s.RequireAuth = true
	s.OIDCIssuer, s.OIDCClientID, s.OIDCClientSecretArn = "https://dex.airstrip.test", "airstrip-apps", "arn:aws:secretsmanager:us-east-1:123456789012:secret:airstrip/dex-abc"
	out, _ := Render(s)
	for _, want := range []string{
		`"authenticate-oidc"`,
		`"Issuer": "https://dex.airstrip.test"`,
		`"AuthorizationEndpoint": "https://dex.airstrip.test/auth"`,
		`"TokenEndpoint": "https://dex.airstrip.test/token"`,
		`"ClientId": "airstrip-apps"`,
		`{{resolve:secretsmanager:arn:aws:secretsmanager:us-east-1:123456789012:secret:airstrip/dex-abc:SecretString}}`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("oidc auth action missing %s", want)
		}
	}
	// The client secret value itself must never be rendered into the template.
	if strings.Contains(out, "authenticate-cognito") {
		t.Fatal("cognito action must be gone")
	}
	plain, _ := Render(spec())
	if strings.Contains(plain, "authenticate-oidc") {
		t.Fatal("auth action must be absent by default")
	}
}

func TestStorage(t *testing.T) {
	s := spec()
	s.HasStorage, s.StorageRetention = true, 90
	out, _ := Render(s)
	for _, want := range []string{`"AWS::S3::Bucket"`, `"ExpirationInDays": 90`, `"S3_BUCKET"`, `"BlockPublicAcls": true`, `"DeletionPolicy": "Retain"`, `arn:aws:s3:::airstrip-app-demo-123456789012/*`, `"VersioningConfiguration"`, `"NoncurrentDays": 30`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s", want)
		}
	}
	s.StorageRetention = 0
	out, _ = Render(s)
	if strings.Contains(out, "ExpirationInDays") {
		t.Fatal("forever must not expire current objects")
	}
	if !strings.Contains(out, `"NoncurrentDays": 30`) {
		t.Fatal("forever still expires old versions")
	}
	if strings.Contains(spec_plain(), "AWS::S3::Bucket") {
		t.Fatal("no bucket by default")
	}
	if n := BucketName("airstrip", strings.Repeat("a", 40), "123456789012"); len(n) > 63 {
		t.Fatalf("bucket name too long: %d", len(n))
	}
}

func spec_plain() string { out, _ := Render(spec()); return out }

func TestValidate(t *testing.T) {
	s := spec()
	s.ImageURI = ""
	s.RulePriority = 1
	err := Validate(s)
	if err == nil || !strings.Contains(err.Error(), "ImageURI") || !strings.Contains(err.Error(), "RulePriority") {
		t.Fatalf("got %v", err)
	}
}

func TestJobs(t *testing.T) {
	s := spec()
	s.Jobs = []Job{
		{Name: "nightly-report", Schedule: "cron(0 2 * * ? *)", Command: []string{"sh", "-c", "npm run report"}, Enabled: true},
		{Name: "sweep", Schedule: "rate(15 minutes)", Command: []string{"/app/sweep"}, Enabled: false},
	}
	out, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"AWS::Scheduler::Schedule"`, `"JobNightlyReport"`, `"JobSweep"`, `"airstrip-app-demo-nightly-report"`,
		`"cron(0 2 * * ? *)"`, `"State": "DISABLED"`, `"Group": "job:sweep"`, `airstrip-app-demo-scheduler`,
		`\"command\":[\"sh\",\"-c\",\"npm run report\"]`, `"scheduler.amazonaws.com"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s", want)
		}
	}
	if strings.Contains(spec_plain(), "AWS::Scheduler::Schedule") {
		t.Fatal("no schedules by default")
	}
	if got := logicalID("a-1b--c"); got != "A1BC" {
		t.Fatalf("logicalID: %s", got)
	}
}

func TestHeadless(t *testing.T) {
	s := spec()
	s.Headless = true
	s.Jobs = []Job{{Name: "run", Schedule: "rate(1 hour)", Enabled: true}}
	out, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{`"TargetGroup"`, `"ListenerRule"`, `"LoadBalancers"`, `"Input"`, `"Url"`, `SourceSecurityGroupId`} {
		if strings.Contains(out, absent) {
			t.Fatalf("headless template must not contain %s", absent)
		}
	}
	for _, want := range []string{`"DesiredCount": 0`, `"AWS::Scheduler::Schedule"`, `"Group": "job:run"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s", want)
		}
	}
}

// TestWriteForLint dumps representative templates to CFN_LINT_OUT so cfn-lint
// can check the resource property schemas the unit tests cannot.
func TestWriteForLint(t *testing.T) {
	dir := os.Getenv("CFN_LINT_OUT")
	if dir == "" {
		t.Skip("CFN_LINT_OUT not set")
	}
	full := spec()
	full.HasDatabase, full.HasCache, full.HasStorage, full.StorageRetention, full.RequireAuth = true, true, true, 90, true
	full.OIDCIssuer, full.OIDCClientID, full.OIDCClientSecretArn = "https://dex.airstrip.test", "airstrip-apps", "arn:aws:secretsmanager:us-east-1:123456789012:secret:airstrip/dex-abc"
	full.ConsoleOrigin = "https://airstrip.airstrip.test"
	full.Jobs = []Job{{Name: "nightly-report", Schedule: "cron(0 2 * * ? *)", Command: []string{"sh", "-c", "npm run report"}, Enabled: true}}
	headless := spec()
	headless.Headless = true
	headless.Jobs = []Job{{Name: "run", Schedule: "rate(1 hour)", Enabled: false}}
	sl := serverlessSpec()
	sl.HasDatabase, sl.HasStorage, sl.Serverless.Warmer = true, true, true
	for name, s := range map[string]Spec{"web-everything": full, "job-app": headless, "plain": spec(), "serverless": sl} {
		out, err := Render(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCABundleEnv(t *testing.T) {
	sp := spec()
	sp.CABundlePath = "/workspace/.platform/rds-global-bundle.pem"
	out, err := Render(sp)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"NODE_EXTRA_CA_CERTS"`, `"PGSSLROOTCERT"`, `/workspace/.platform/rds-global-bundle.pem`} {
		if !strings.Contains(out, want) {
			t.Errorf("template should carry %s", want)
		}
	}
	plain, _ := Render(spec())
	if strings.Contains(plain, "NODE_EXTRA_CA_CERTS") {
		t.Error("no bundle path, no env var")
	}
}
