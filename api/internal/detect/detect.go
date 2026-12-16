// Package detect inspects a checked-out repository and proposes a build plan,
// the way hosted static-site platforms pre-fill "framework preset", "build command" and
// "output directory". Everything it returns is a default the user can edit in
// the UI before the first deploy.
package detect

import (
	"encoding/json"
	"io/fs"
	"strings"

	"airstrip/api/internal/domain"
)

// Builder is the mechanism used to turn source into an image.
type Builder string

const (
	// BuilderDockerfile uses the repo's own Dockerfile verbatim.
	BuilderDockerfile Builder = "dockerfile"
	// BuilderBuildpacks runs Cloud Native Buildpacks (Paketo) via `pack`.
	BuilderBuildpacks Builder = "buildpacks"
	// BuilderStatic builds a static site then serves it with nginx via the
	// Paketo web-servers buildpack. Used for Vite, CRA, plain HTML, etc.
	BuilderStatic Builder = "static"
)

// Framework is the detected preset, used for UI labels and defaults only.
type Framework string

const (
	FrameworkUnknown    Framework = "unknown"
	FrameworkDockerfile Framework = "dockerfile"
	FrameworkNext       Framework = "next"
	FrameworkVite       Framework = "vite"
	FrameworkCRA        Framework = "create-react-app"
	FrameworkAstro      Framework = "astro"
	FrameworkSvelteKit  Framework = "sveltekit"
	FrameworkNuxt       Framework = "nuxt"
	FrameworkRemix      Framework = "remix"
	FrameworkNode       Framework = "node"
	FrameworkPython     Framework = "python"
	FrameworkGo         Framework = "go"
	FrameworkStatic     Framework = "static"
)

// Plan is what the builder needs. Empty strings mean "let the buildpack
// decide" (e.g. StartCommand for Next.js is `npm start`).
type Plan struct {
	Framework    Framework `json:"framework"`
	Builder      Builder   `json:"builder"`
	BuildCommand string    `json:"buildCommand"`
	StartCommand string    `json:"startCommand"`
	OutputDir    string    `json:"outputDir"`
	Port         int       `json:"port"`
	// Env are buildpack configuration variables (BP_*), not app env.
	Env map[string]string `json:"env"`
	// Notes are human-readable reasons shown in the UI.
	Notes []string `json:"notes"`

	// Runtime is how the app deploys, decided from the framework and its
	// manifest: static files, the framework's functions, or a container.
	// RuntimeReason says why in the words the wizard shows. StaticMode is
	// how a static site's paths resolve (spa | pages); Adapter names the
	// serverless adapter (opennext | nitro). See docs/adr/0001.
	Runtime       domain.Runtime `json:"runtime"`
	RuntimeReason string         `json:"runtimeReason"`
	StaticMode    string         `json:"staticMode,omitempty"`
	Adapter       string         `json:"adapter,omitempty"`
}

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func (p packageJSON) has(dep string) bool {
	_, a := p.Dependencies[dep]
	_, b := p.DevDependencies[dep]
	return a || b
}

func (p packageJSON) script(name string) (string, bool) {
	s, ok := p.Scripts[name]
	return s, ok
}

// Detect inspects the repository root and returns the best-guess Plan.
func Detect(root fs.FS) Plan {
	exists := func(name string) bool {
		_, err := fs.Stat(root, name)
		return err == nil
	}

	// 1. A Dockerfile always wins. If someone went to the trouble, honor it.
	if exists("Dockerfile") {
		p := Plan{
			Framework: FrameworkDockerfile,
			Builder:   BuilderDockerfile,
			Port:      8080,
			Notes:     []string{"Dockerfile found; using it as-is. Set PORT in the container to 8080 or change the port here."},
		}
		p.container("A Dockerfile is a container by definition.")
		return p
	}

	// 2. Node ecosystem.
	if exists("package.json") {
		return detectNode(root)
	}

	// 3. Python.
	if exists("requirements.txt") || exists("pyproject.toml") || exists("Pipfile") {
		p := Plan{
			Framework: FrameworkPython,
			Builder:   BuilderBuildpacks,
			Port:      8080,
			Env:       map[string]string{},
			Notes:     []string{"Python project detected. A Procfile with a `web:` line is the most reliable way to set the start command."},
		}
		if exists("Procfile") {
			p.Notes = append(p.Notes, "Procfile found; its `web:` process will be used.")
		}
		p.container("Python apps run as a container.")
		return p
	}

	// 4. Go.
	if exists("go.mod") {
		p := Plan{
			Framework: FrameworkGo,
			Builder:   BuilderBuildpacks,
			Port:      8080,
			Env:       map[string]string{},
			Notes:     []string{"Go module detected. The buildpack builds ./ by default; set BP_GO_TARGETS for a different main package."},
		}
		p.container("Go apps run as a container.")
		return p
	}

	// 5. Plain static site.
	if exists("index.html") {
		p := Plan{
			Framework: FrameworkStatic,
			Builder:   BuilderStatic,
			OutputDir: ".",
			Port:      8080,
			Env:       staticEnv("."),
			Notes:     []string{"index.html at the repo root; serving the repository as a static site."},
		}
		p.static(domain.StaticModePages, "Plain HTML deploys as static files; nothing runs.")
		return p
	}

	p := Plan{
		Framework: FrameworkUnknown,
		Builder:   BuilderBuildpacks,
		Port:      8080,
		Env:       map[string]string{},
		Notes:     []string{"Could not detect a framework. Buildpacks will try; add a Dockerfile if the build fails."},
	}
	p.container("No framework was recognized, so this app runs as a container.")
	return p
}

func detectNode(root fs.FS) Plan {
	var pkg packageJSON
	if b, err := fs.ReadFile(root, "package.json"); err == nil {
		_ = json.Unmarshal(b, &pkg)
	}
	build, hasBuild := pkg.script("build")
	start, hasStart := pkg.script("start")

	base := Plan{
		Builder: BuilderBuildpacks,
		Port:    8080,
		Env:     map[string]string{},
	}
	if hasBuild {
		base.BuildCommand = "npm run build"
		base.Env["BP_NODE_RUN_SCRIPTS"] = "build"
	}
	// A dependency that holds a connection open decides the runtime for
	// every framework below: the adapters do not carry websockets.
	socket := socketDep(pkg)

	switch {
	case pkg.has("next"):
		base.Framework = FrameworkNext
		if hasStart {
			base.StartCommand = "npm start"
		} else {
			base.StartCommand = "npx next start -p $PORT"
		}
		base.Notes = append(base.Notes, "Next.js detected; built with `next build` and served with `next start`.")
		if strings.Contains(build, "export") || nextExportRe.MatchString(readAny(root, configFiles["next"])) {
			p := staticPlan(FrameworkNext, "out", "Next.js static export detected (`next export`).")
			p.static(domain.StaticModePages, "Next.js is set to export static files (output: \"export\"), so nothing runs.")
			return p
		}
		switch {
		case socket != "":
			base.container(socket + " needs a server that stays up (websockets), so this app runs as a container.")
		case hasStart && customStartRe.MatchString(start) && !strings.Contains(start, "next start"):
			base.container("Next.js with a custom server (" + start + ") runs as a container.")
		case existsAny(root, "server.js", "server.mjs", "server.ts") != "":
			base.container("Next.js with a custom server (" + existsAny(root, "server.js", "server.mjs", "server.ts") + ") runs as a container.")
		default:
			base.serverless(AdapterOpenNext, "Next.js deploys serverless through its adapter, so nothing stays up between requests.")
		}
		return base

	case pkg.has("nuxt"):
		base.Framework = FrameworkNuxt
		base.StartCommand = "node .output/server/index.mjs"
		base.Notes = append(base.Notes, "Nuxt detected; serving the Nitro output.")
		switch {
		case nuxtNoSSRRe.MatchString(readAny(root, configFiles["nuxt"])):
			p := staticPlan(FrameworkNuxt, ".output/public", "Nuxt with ssr: false generates a static site.")
			p.BuildCommand = "npx nuxt generate"
			p.static(domain.StaticModePages, "Nuxt is set to ssr: false, so it generates static files and nothing runs.")
			return p
		case socket != "":
			base.container(socket + " needs a server that stays up (websockets), so this app runs as a container.")
		default:
			base.serverless(AdapterNitro, "Nuxt deploys serverless through Nitro's AWS preset, so nothing stays up between requests.")
		}
		return base

	case pkg.has("@sveltejs/kit"):
		base.Framework = FrameworkSvelteKit
		if pkg.has("@sveltejs/adapter-static") {
			p := staticPlan(FrameworkSvelteKit, "build", "SvelteKit with adapter-static detected.")
			p.static(domain.StaticModePages, "SvelteKit is using adapter-static, so it builds static files and nothing runs.")
			return p
		}
		base.StartCommand = "node build"
		base.Notes = append(base.Notes, "SvelteKit detected; assumes @sveltejs/adapter-node. Use adapter-static for a static site.")
		base.container("SvelteKit with adapter-node runs as a container. Use @sveltejs/adapter-static for a static site.")
		return base

	case pkg.has("@remix-run/dev") || pkg.has("@react-router/dev"):
		base.Framework = FrameworkRemix
		base.StartCommand = "npm start"
		base.Notes = append(base.Notes, "Remix / React Router framework detected.")
		base.container("Remix runs as a container.")
		return base

	case pkg.has("astro"):
		if pkg.has("@astrojs/node") {
			base.Framework = FrameworkAstro
			base.StartCommand = "node ./dist/server/entry.mjs"
			base.container("Astro with the Node adapter renders on a server, so this app runs as a container.")
			return base
		}
		p := staticPlan(FrameworkAstro, "dist", "Astro static site detected.")
		p.static(domain.StaticModePages, "Astro builds static files; nothing runs.")
		return p

	case pkg.has("vite"):
		// Vite without a server framework is a static SPA. This is the case
		// a designer's `npm create vite` app lands in.
		p := staticPlan(FrameworkVite, "dist", "Vite app detected; building with `npm run build` and serving dist/.")
		p.static(domain.StaticModeSPA, "Vite builds static files; nothing runs.")
		return p

	case pkg.has("react-scripts"):
		p := staticPlan(FrameworkCRA, "build", "Create React App detected; serving build/.")
		p.static(domain.StaticModeSPA, "Create React App builds static files; nothing runs.")
		return p
	}

	// Generic Node server (express, fastify, hono, ...).
	base.Framework = FrameworkNode
	if hasStart {
		base.StartCommand = "npm start"
	} else if _, err := fs.Stat(root, "server.js"); err == nil {
		base.StartCommand = "node server.js"
	} else if _, err := fs.Stat(root, "index.js"); err == nil {
		base.StartCommand = "node index.js"
	}
	if base.StartCommand == "" {
		base.Notes = append(base.Notes, "No `start` script found; set a start command or the deploy will fail health checks.")
	}
	base.Notes = append(base.Notes, "Node project detected. The app must listen on $PORT.")
	base.container("A Node server runs as a container.")
	return base
}

func staticPlan(fw Framework, outputDir, note string) Plan {
	return Plan{
		Framework:    fw,
		Builder:      BuilderStatic,
		BuildCommand: "npm run build",
		OutputDir:    outputDir,
		Port:         8080,
		Env:          staticEnv(outputDir),
		Notes:        []string{note},
	}
}

// BuildEnv derives the BP_* variables for a build from the user-editable
// plan fields. It is the single translation from "what the user typed" to
// "what the buildpack understands":
//
//   - build command "npm run X [Y]" → BP_NODE_RUN_SCRIPTS=X,Y
//   - static builder → nginx serving outputDir with SPA fallback
//
// Anything else (an arbitrary shell build command) cannot be expressed to a
// buildpack; the UI warns and suggests a Dockerfile for those.
func BuildEnv(builder Builder, buildCommand, outputDir string) map[string]string {
	env := map[string]string{}
	if builder == BuilderDockerfile {
		return env
	}
	if scripts := npmScripts(buildCommand); scripts != "" {
		env["BP_NODE_RUN_SCRIPTS"] = scripts
	}
	if builder == BuilderStatic {
		if outputDir == "" {
			outputDir = "."
		}
		for k, v := range staticEnv(outputDir) {
			if _, set := env[k]; !set {
				env[k] = v
			}
		}
		if _, ok := env["BP_NODE_RUN_SCRIPTS"]; !ok && buildCommand == "" {
			// Plain static site with no build step.
			delete(env, "BP_NODE_RUN_SCRIPTS")
		}
	}
	return env
}

// npmScripts extracts "a,b" from "npm run a && npm run b" style commands.
func npmScripts(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	var names []string
	for _, part := range strings.Split(cmd, "&&") {
		fields := strings.Fields(part)
		switch {
		case len(fields) >= 3 && fields[0] == "npm" && fields[1] == "run":
			names = append(names, fields[2])
		case len(fields) >= 3 && (fields[0] == "pnpm" || fields[0] == "yarn") && fields[1] == "run":
			names = append(names, fields[2])
		case len(fields) == 2 && (fields[0] == "pnpm" || fields[0] == "yarn"):
			names = append(names, fields[1])
		default:
			return ""
		}
	}
	return strings.Join(names, ",")
}

// staticEnv configures the Paketo web-servers buildpack to build the site (if
// there is a package.json) and serve outputDir with nginx, with SPA fallback
// so client-side routing works.
func staticEnv(outputDir string) map[string]string {
	return map[string]string{
		"BP_NODE_RUN_SCRIPTS":             "build",
		"BP_WEB_SERVER":                   "nginx",
		"BP_WEB_SERVER_ROOT":              outputDir,
		"BP_WEB_SERVER_ENABLE_PUSH_STATE": "true",
	}
}
