package detect

import (
	"testing"
	"testing/fstest"

	"airstrip/api/internal/domain"
)

func tree(files map[string]string) fstest.MapFS {
	fs := fstest.MapFS{}
	for name, body := range files {
		fs[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fs
}

// The runtime decision is a table over the manifest and four config files,
// never a guess about behavior. One case per row of ADR 0001 section 3.
func TestRuntimeTable(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		runtime domain.Runtime
		mode    string
		adapter string
		reason  string
	}{
		{"dockerfile", map[string]string{"Dockerfile": "FROM x"}, domain.RuntimeContainer, "", "", "Dockerfile"},
		{"next", map[string]string{"package.json": `{"dependencies":{"next":"15","react":"19"},"scripts":{"build":"next build","start":"next start"}}`}, domain.RuntimeServerless, "", AdapterOpenNext, "adapter"},
		{"next export in config", map[string]string{"package.json": `{"dependencies":{"next":"15"},"scripts":{"build":"next build"}}`, "next.config.mjs": "export default { output: 'export' }"}, domain.RuntimeStatic, domain.StaticModePages, "", "export"},
		{"next custom server script", map[string]string{"package.json": `{"dependencies":{"next":"15"},"scripts":{"build":"next build","start":"node server.js"}}`}, domain.RuntimeContainer, "", "", "custom server"},
		{"next custom server file", map[string]string{"package.json": `{"dependencies":{"next":"15"},"scripts":{"build":"next build","start":"next start"}}`, "server.ts": "x"}, domain.RuntimeContainer, "", "", "custom server"},
		{"next with socket.io", map[string]string{"package.json": `{"dependencies":{"next":"15","socket.io":"4"},"scripts":{"build":"next build","start":"next start"}}`}, domain.RuntimeContainer, "", "", "socket.io"},
		{"nuxt", map[string]string{"package.json": `{"dependencies":{"nuxt":"3"},"scripts":{"build":"nuxt build"}}`}, domain.RuntimeServerless, "", AdapterNitro, "Nitro"},
		{"nuxt ssr false", map[string]string{"package.json": `{"dependencies":{"nuxt":"3"},"scripts":{"build":"nuxt build"}}`, "nuxt.config.ts": "export default defineNuxtConfig({ ssr: false })"}, domain.RuntimeStatic, domain.StaticModePages, "", "ssr: false"},
		{"sveltekit static", map[string]string{"package.json": `{"devDependencies":{"@sveltejs/kit":"2","@sveltejs/adapter-static":"3"},"scripts":{"build":"vite build"}}`}, domain.RuntimeStatic, domain.StaticModePages, "", "adapter-static"},
		{"sveltekit node", map[string]string{"package.json": `{"devDependencies":{"@sveltejs/kit":"2","@sveltejs/adapter-node":"5"},"scripts":{"build":"vite build"}}`}, domain.RuntimeContainer, "", "", "adapter-node"},
		{"astro static", map[string]string{"package.json": `{"dependencies":{"astro":"5"},"scripts":{"build":"astro build"}}`}, domain.RuntimeStatic, domain.StaticModePages, "", "static files"},
		{"astro node", map[string]string{"package.json": `{"dependencies":{"astro":"5","@astrojs/node":"9"},"scripts":{"build":"astro build"}}`}, domain.RuntimeContainer, "", "", "Node adapter"},
		{"vite", map[string]string{"package.json": `{"devDependencies":{"vite":"6"},"scripts":{"build":"vite build"}}`}, domain.RuntimeStatic, domain.StaticModeSPA, "", "static files"},
		{"cra", map[string]string{"package.json": `{"dependencies":{"react-scripts":"5"},"scripts":{"build":"react-scripts build"}}`}, domain.RuntimeStatic, domain.StaticModeSPA, "", "static files"},
		{"remix", map[string]string{"package.json": `{"devDependencies":{"@remix-run/dev":"2"},"scripts":{"build":"remix build","start":"remix-serve"}}`}, domain.RuntimeContainer, "", "", "Remix"},
		{"express", map[string]string{"package.json": `{"dependencies":{"express":"4"},"scripts":{"start":"node index.js"}}`}, domain.RuntimeContainer, "", "", "Node server"},
		{"python", map[string]string{"requirements.txt": "flask"}, domain.RuntimeContainer, "", "", "Python"},
		{"go", map[string]string{"go.mod": "module x"}, domain.RuntimeContainer, "", "", "Go"},
		{"plain html", map[string]string{"index.html": "<h1>hi</h1>"}, domain.RuntimeStatic, domain.StaticModePages, "", "Plain HTML"},
		{"unknown", map[string]string{"README.md": "x"}, domain.RuntimeContainer, "", "", "No framework"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := Detect(tree(c.files))
			if p.Runtime != c.runtime {
				t.Fatalf("runtime %q, want %q (%s)", p.Runtime, c.runtime, p.RuntimeReason)
			}
			if p.StaticMode != c.mode {
				t.Fatalf("static mode %q, want %q", p.StaticMode, c.mode)
			}
			if p.Adapter != c.adapter {
				t.Fatalf("adapter %q, want %q", p.Adapter, c.adapter)
			}
			if !contains(p.RuntimeReason, c.reason) {
				t.Fatalf("reason %q should mention %q", p.RuntimeReason, c.reason)
			}
		})
	}
}

// A static runtime needs files; serverless needs an adapter; container is
// always possible. What Settings and the wizard say when a choice does not fit.
func TestSupports(t *testing.T) {
	if ok, _ := Supports(domain.RuntimeContainer, FrameworkVite, BuilderStatic); !ok {
		t.Fatal("container always fits")
	}
	if ok, _ := Supports(domain.RuntimeStatic, FrameworkVite, BuilderStatic); !ok {
		t.Fatal("vite is static")
	}
	if ok, why := Supports(domain.RuntimeStatic, FrameworkNode, BuilderBuildpacks); ok || !contains(why, "server") {
		t.Fatalf("a node server is not static: %v %q", ok, why)
	}
	if ok, _ := Supports(domain.RuntimeServerless, FrameworkNext, BuilderBuildpacks); !ok {
		t.Fatal("next has an adapter")
	}
	if ok, why := Supports(domain.RuntimeServerless, FrameworkGo, BuilderBuildpacks); ok || !contains(why, "Go") {
		t.Fatalf("go has no adapter: %v %q", ok, why)
	}
	if ok, _ := Supports("", FrameworkGo, BuilderBuildpacks); !ok {
		t.Fatal("empty reads as container")
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
