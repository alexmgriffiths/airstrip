package detect

import (
	"io/fs"
	"regexp"
	"strings"

	"airstrip/api/internal/domain"
)

// Adapter names the framework adapter behind a serverless plan.
const (
	AdapterOpenNext = "opennext" // Next.js via OpenNext
	AdapterNitro    = "nitro"    // Nuxt via Nitro's aws-lambda preset
)

// socketDeps are the dependencies that state, in the manifest, that the app
// holds a connection open. The adapters do not carry websockets, and this
// is the one runtime behavior a dependency list says plainly.
var socketDeps = []string{"ws", "socket.io", "@nestjs/websockets", "sockjs", "uWebSockets.js", "@fastify/websocket", "engine.io"}

// configFiles are the framework config files the runtime decision reads,
// each for one thing: Next's output mode, SvelteKit's adapter, Nuxt's ssr
// flag. The repository snapshot fetches exactly these (ghapp.SnapshotFor).
var configFiles = map[string][]string{
	"next":   {"next.config.js", "next.config.mjs", "next.config.cjs", "next.config.ts"},
	"nuxt":   {"nuxt.config.js", "nuxt.config.ts", "nuxt.config.mjs"},
	"svelte": {"svelte.config.js", "svelte.config.ts", "svelte.config.mjs"},
	"astro":  {"astro.config.mjs", "astro.config.js", "astro.config.ts"},
}

// ConfigFiles is every file the decision may read, for the snapshot.
func ConfigFiles() []string {
	var out []string
	for _, names := range configFiles {
		out = append(out, names...)
	}
	return out
}

var (
	nextExportRe  = regexp.MustCompile(`output\s*:\s*['"]export['"]`)
	nuxtNoSSRRe   = regexp.MustCompile(`ssr\s*:\s*false`)
	customStartRe = regexp.MustCompile(`(^|\s)(node|tsx|ts-node|bun)\s`)
)

func readAny(root fs.FS, names []string) string {
	for _, n := range names {
		if b, err := fs.ReadFile(root, n); err == nil {
			return string(b)
		}
	}
	return ""
}

func existsAny(root fs.FS, names ...string) string {
	for _, n := range names {
		if _, err := fs.Stat(root, n); err == nil {
			return n
		}
	}
	return ""
}

// socketDep is the first websocket dependency the manifest names, or "".
func socketDep(pkg packageJSON) string {
	for _, d := range socketDeps {
		if pkg.has(d) {
			return d
		}
	}
	return ""
}

// container marks a plan as a container with a reason.
func (p *Plan) container(reason string) {
	p.Runtime, p.RuntimeReason, p.StaticMode, p.Adapter = domain.RuntimeContainer, reason, "", ""
}

// static marks a plan as static files with a path mode and a reason.
func (p *Plan) static(mode, reason string) {
	p.Runtime, p.RuntimeReason, p.StaticMode, p.Adapter = domain.RuntimeStatic, reason, mode, ""
}

// serverless marks a plan as the framework's functions.
func (p *Plan) serverless(adapter, reason string) {
	p.Runtime, p.RuntimeReason, p.StaticMode, p.Adapter = domain.RuntimeServerless, reason, "", adapter
}

// Supports reports whether a framework can run as the runtime at all, and
// if not, why, in the words the wizard and Settings show. Container is
// always possible; static needs files to serve; serverless needs an
// adapter the platform carries.
func Supports(rt domain.Runtime, fw Framework, b Builder) (bool, string) {
	switch rt.OrDefault() {
	case domain.RuntimeContainer:
		return true, ""
	case domain.RuntimeStatic:
		if b == BuilderStatic {
			return true, ""
		}
		return false, "a static site needs a build that produces files; this app's build produces a server"
	case domain.RuntimeServerless:
		switch fw {
		case FrameworkNext, FrameworkNuxt:
			return true, ""
		}
		return false, "serverless needs a framework adapter, which exists for Next.js and Nuxt; " + frameworkName(fw) + " runs as a container"
	}
	return false, "unknown runtime"
}

// AdapterFor is the serverless adapter a framework deploys through.
func AdapterFor(fw Framework) string {
	switch fw {
	case FrameworkNext:
		return AdapterOpenNext
	case FrameworkNuxt:
		return AdapterNitro
	}
	return ""
}

func frameworkName(fw Framework) string {
	switch fw {
	case FrameworkNext:
		return "Next.js"
	case FrameworkVite:
		return "Vite"
	case FrameworkCRA:
		return "Create React App"
	case FrameworkAstro:
		return "Astro"
	case FrameworkSvelteKit:
		return "SvelteKit"
	case FrameworkNuxt:
		return "Nuxt"
	case FrameworkRemix:
		return "Remix"
	case FrameworkNode:
		return "Node"
	case FrameworkPython:
		return "Python"
	case FrameworkGo:
		return "Go"
	case FrameworkStatic:
		return "a plain HTML site"
	case FrameworkDockerfile:
		return "a Dockerfile app"
	}
	return "this app"
}

// FrameworkName is the display name of a framework.
func FrameworkName(fw Framework) string {
	return strings.ToUpper(frameworkName(fw)[:1]) + frameworkName(fw)[1:]
}
