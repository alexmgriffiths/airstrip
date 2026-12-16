package stacks

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestBuildShellAndVariableTransport(t *testing.T) {
	raw, err := os.ReadFile("../../../builder/buildspec.yml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Phases map[string]struct {
			Commands []string `yaml:"commands"`
		} `yaml:"phases"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	for phase, p := range spec.Phases {
		cmd := exec.Command("bash", "-n")
		cmd.Stdin = strings.NewReader(strings.Join(p.Commands, "\n"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", phase, err, out)
		}
	}
	build := strings.Join(spec.Phases["build"].Commands, "\n")
	helper := regexp.MustCompile(`(?s)run_app\(\) \{.*?\n\s*\}`).FindString(build)
	if helper == "" {
		t.Fatal("missing build variable transport")
	}
	cmd := exec.Command("bash", "-c", helper+`\nrun_app node -e 'const assert=require("node:assert/strict");assert.equal(process.env.VITE_TEST, process.env.EXPECTED);assert.equal(process.env.GITHUB_TOKEN,undefined);assert.equal(process.env.APP_BUILD_VAR_VITE_TEST,undefined)'`)
	// Deliberately include shell metacharacters and newlines; these are data.
	value := "quote'\" $(false) `false` $HOME\nsecond line"
	cmd.Args[len(cmd.Args)-1] = strings.Replace(cmd.Args[len(cmd.Args)-1], `\nrun_app`, "\nrun_app", 1)
	cmd.Env = append(os.Environ(), "APP_BUILD_VAR_VITE_TEST="+value, "EXPECTED="+value, "GITHUB_TOKEN=temporary-source-token")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("variable transport: %v\n%s", err, out)
	}
}
