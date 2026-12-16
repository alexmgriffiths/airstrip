package repoconfig

import (
	"strings"
	"testing"
	"testing/fstest"
)

const sample = `{
  "$schema": "https://airstrip.platform.test/airstrip.schema.json",
  "kind": "web",
  "build": { "builder": "buildpacks", "buildCommand": "npm run build" },
  "deploy": { "startCommand": "npm start", "healthPath": "/healthz", "cpu": 512, "memoryMb": 1024, "replicas": 2, "requireSignIn": true, "colour": "blue" },
  "addons": { "database": true, "storage": { "retentionDays": 365 } },
  "jobs": [
    { "name": "Nightly-Report", "runs": "0 2 * * *", "command": "npm run report", "timeoutMinutes": 30 },
    { "name": "broken", "runs": "banana", "command": "x" }
  ],
  "extra": 1
}`

func TestParse(t *testing.T) {
	c, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if *c.Kind != "web" || *c.Builder != "buildpacks" || *c.BuildCommand != "npm run build" || *c.StartCommand != "npm start" || *c.HealthPath != "/healthz" {
		t.Fatalf("build/deploy: %+v", c)
	}
	if *c.CPU != 512 || *c.MemoryMB != 1024 || *c.Replicas != 2 || !*c.RequireSignIn || !*c.Database || !c.StorageWanted || *c.StorageDays != 365 {
		t.Fatalf("sizing/addons: %+v", c)
	}
	if len(c.Jobs) != 1 || c.Jobs[0].Name != "nightly-report" || c.Jobs[0].TimeoutMinutes != 30 {
		t.Fatalf("jobs: %+v", c.Jobs)
	}
	joined := strings.Join(c.Warnings, "\n")
	for _, want := range []string{`unknown key "extra"`, `unknown key "colour" in deploy`, "jobs[1] (broken)"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warnings missing %q in %q", want, joined)
		}
	}
	if len(c.Applied) < 8 {
		t.Fatalf("applied: %v", c.Applied)
	}
}

func TestJobApp(t *testing.T) {
	c, err := Parse([]byte(`{"kind":"job","deploy":{"startCommand":"python sync.py"},"schedule":{"runs":"30 6 * * 1-5","timeoutMinutes":15}}`))
	if err != nil {
		t.Fatal(err)
	}
	if *c.Kind != "job" || *c.Schedule != "30 6 * * 1-5" || *c.TimeoutMinutes != 15 || len(c.Warnings) != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestBadValuesWarnNotFail(t *testing.T) {
	c, err := Parse([]byte(`{"kind":"banana","deploy":{"cpu":300,"port":80},"addons":{"storage":"yes"},"schedule":{"timeoutMinutes":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Kind != nil || c.CPU != nil || c.Port != nil || c.StorageWanted || c.TimeoutMinutes != nil || len(c.Warnings) != 5 {
		t.Fatalf("%+v", c)
	}
}

func TestLoad(t *testing.T) {
	if c, err := Load(fstest.MapFS{}, "airstrip.json"); c != nil || err != nil {
		t.Fatalf("absent: %v %v", c, err)
	}
	if _, err := Load(fstest.MapFS{"airstrip.json": {Data: []byte("{nope")}}, "airstrip.json"); err == nil {
		t.Fatal("garbage must be an error")
	}
	c, err := Load(fstest.MapFS{"airstrip.json": {Data: []byte(`{"addons":{"storage":true}}`)}}, "airstrip.json")
	if err != nil || !c.StorageWanted || *c.StorageDays != 90 {
		t.Fatalf("%+v %v", c, err)
	}
}
