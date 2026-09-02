package detect

import (
	"testing"
	"testing/fstest"
)

func repo(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

func TestDockerfileWins(t *testing.T) {
	p := Detect(repo(map[string]string{
		"Dockerfile":   "FROM node",
		"package.json": `{"dependencies":{"next":"15"}}`,
	}))
	if p.Builder != BuilderDockerfile || p.Framework != FrameworkDockerfile {
		t.Fatalf("got %+v", p)
	}
}

func TestVite(t *testing.T) {
	p := Detect(repo(map[string]string{
		"package.json": `{"scripts":{"build":"vite build"},"devDependencies":{"vite":"6"},"dependencies":{"react":"19"}}`,
	}))
	if p.Framework != FrameworkVite || p.Builder != BuilderStatic {
		t.Fatalf("got %+v", p)
	}
	if p.OutputDir != "dist" || p.BuildCommand != "npm run build" {
		t.Fatalf("got %+v", p)
	}
	if p.Env["BP_WEB_SERVER_ROOT"] != "dist" || p.Env["BP_WEB_SERVER"] != "nginx" {
		t.Fatalf("static env not set: %+v", p.Env)
	}
}

func TestNext(t *testing.T) {
	p := Detect(repo(map[string]string{
		"package.json": `{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"15","react":"19"}}`,
	}))
	if p.Framework != FrameworkNext || p.Builder != BuilderBuildpacks {
		t.Fatalf("got %+v", p)
	}
	if p.StartCommand != "npm start" || p.Env["BP_NODE_RUN_SCRIPTS"] != "build" {
		t.Fatalf("got %+v", p)
	}
}

func TestNextStaticExport(t *testing.T) {
	p := Detect(repo(map[string]string{
		"package.json": `{"scripts":{"build":"next build && next export"},"dependencies":{"next":"13"}}`,
	}))
	if p.Builder != BuilderStatic || p.OutputDir != "out" {
		t.Fatalf("got %+v", p)
	}
}

func TestVitePresenceDoesNotOverrideServerFrameworks(t *testing.T) {
	// SvelteKit and Astro both depend on vite; they must not be classified as
	// a bare Vite SPA.
	p := Detect(repo(map[string]string{
		"package.json": `{"scripts":{"build":"vite build"},"devDependencies":{"vite":"6","@sveltejs/kit":"2"}}`,
	}))
	if p.Framework != FrameworkSvelteKit {
		t.Fatalf("got %+v", p)
	}
}

func TestGenericNode(t *testing.T) {
	p := Detect(repo(map[string]string{
		"package.json": `{"scripts":{"start":"node server.js"},"dependencies":{"express":"4"}}`,
	}))
	if p.Framework != FrameworkNode || p.StartCommand != "npm start" || p.BuildCommand != "" {
		t.Fatalf("got %+v", p)
	}
}

func TestNodeWithoutStart(t *testing.T) {
	p := Detect(repo(map[string]string{
		"package.json": `{"dependencies":{"express":"4"}}`,
		"index.js":     "",
	}))
	if p.StartCommand != "node index.js" {
		t.Fatalf("got %+v", p)
	}
}

func TestPythonGoStaticUnknown(t *testing.T) {
	cases := []struct {
		files map[string]string
		want  Framework
	}{
		{map[string]string{"requirements.txt": "flask"}, FrameworkPython},
		{map[string]string{"pyproject.toml": ""}, FrameworkPython},
		{map[string]string{"go.mod": "module x"}, FrameworkGo},
		{map[string]string{"index.html": "<h1>hi</h1>"}, FrameworkStatic},
		{map[string]string{"README.md": ""}, FrameworkUnknown},
	}
	for _, c := range cases {
		if p := Detect(repo(c.files)); p.Framework != c.want {
			t.Errorf("files %v: got %s want %s", c.files, p.Framework, c.want)
		}
	}
}

func TestBuildEnv(t *testing.T) {
	env := BuildEnv(BuilderStatic, "npm run build", "dist")
	if env["BP_NODE_RUN_SCRIPTS"] != "build" || env["BP_WEB_SERVER_ROOT"] != "dist" || env["BP_WEB_SERVER"] != "nginx" {
		t.Fatalf("static: %v", env)
	}
	env = BuildEnv(BuilderBuildpacks, "npm run lint && npm run build:prod", "")
	if env["BP_NODE_RUN_SCRIPTS"] != "lint,build:prod" {
		t.Fatalf("multi: %v", env)
	}
	if env := BuildEnv(BuilderBuildpacks, "make all", ""); len(env) != 0 {
		t.Fatalf("shell command should yield nothing: %v", env)
	}
	if env := BuildEnv(BuilderDockerfile, "npm run build", "dist"); len(env) != 0 {
		t.Fatalf("dockerfile should yield nothing: %v", env)
	}
	if env := BuildEnv(BuilderStatic, "", "."); env["BP_WEB_SERVER_ROOT"] != "." {
		t.Fatalf("plain static: %v", env)
	}
}
