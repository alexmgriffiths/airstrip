// Package detect inspects a checked-out repository and proposes a build plan,
// the way Cloudflare Pages pre-fills "framework preset", "build command" and
// "output directory". Everything it returns is a default the user can edit in
// the UI before the first deploy.
package detect

import (
	"encoding/json"
	"io/fs"
	"strings"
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
		return Plan{
			Framework: FrameworkDockerfile,
			Builder:   BuilderDockerfile,
			Port:      8080,
			Notes:     []string{"Dockerfile found; using it as-is. Set PORT in the container to 8080 or change the port here."},
		}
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
		return p
	}

	// 4. Go.
	if exists("go.mod") {
		return Plan{
			Framework: FrameworkGo,
			Builder:   BuilderBuildpacks,
			Port:      8080,
			Env:       map[string]string{},
			Notes:     []string{"Go module detected. The buildpack builds ./ by default; set BP_GO_TARGETS for a different main package."},
		}
	}

	// 5. Plain static site.
	if exists("index.html") {
		return Plan{
			Framework: FrameworkStatic,
			Builder:   BuilderStatic,
			OutputDir: ".",
			Port:      8080,
			Env:       staticEnv("."),
			Notes:     []string{"index.html at the repo root; serving the repository as a static site."},
		}
	}

	return Plan{
		Framework: FrameworkUnknown,
		Builder:   BuilderBuildpacks,
		Port:      8080,
		Env:       map[string]string{},
		Notes:     []string{"Could not detect a framework. Buildpacks will try; add a Dockerfile if the build fails."},
	}
}

func detectNode(root fs.FS) Plan {
	var pkg packageJSON
	if b, err := fs.ReadFile(root, "package.json"); err == nil {
		_ = json.Unmarshal(b, &pkg)
	}
	build, hasBuild := pkg.script("build")
	_, hasStart := pkg.script("start")

	base := Plan{
		Builder: BuilderBuildpacks,
		Port:    8080,
		Env:     map[string]string{},
	}
	if hasBuild {
		base.BuildCommand = "npm run build"
		base.Env["BP_NODE_RUN_SCRIPTS"] = "build"
	}

	switch {
	case pkg.has("next"):
		base.Framework = FrameworkNext
		if hasStart {
			base.StartCommand = "npm start"
		} else {
			base.StartCommand = "npx next start -p $PORT"
		}
		base.Notes = append(base.Notes, "Next.js detected; built with `next build` and served with `next start`.")
		if strings.Contains(build, "export") {
			return staticPlan(FrameworkNext, "out", "Next.js static export detected (`next export`).")
		}
		return base

	case pkg.has("nuxt"):
		base.Framework = FrameworkNuxt
		base.StartCommand = "node .output/server/index.mjs"
		base.Notes = append(base.Notes, "Nuxt detected; serving the Nitro output.")
		return base

	case pkg.has("@sveltejs/kit"):
		base.Framework = FrameworkSvelteKit
		base.StartCommand = "node build"
		base.Notes = append(base.Notes, "SvelteKit detected; assumes @sveltejs/adapter-node. Use adapter-static for a static site.")
		return base

	case pkg.has("@remix-run/dev") || pkg.has("@react-router/dev"):
		base.Framework = FrameworkRemix
		base.StartCommand = "npm start"
		base.Notes = append(base.Notes, "Remix / React Router framework detected.")
		return base

	case pkg.has("astro"):
		if pkg.has("@astrojs/node") {
			base.Framework = FrameworkAstro
			base.StartCommand = "node ./dist/server/entry.mjs"
			return base
		}
		return staticPlan(FrameworkAstro, "dist", "Astro static site detected.")

	case pkg.has("vite"):
		// Vite without a server framework is a static SPA. This is the case
		// a designer's `npm create vite` app lands in.
		return staticPlan(FrameworkVite, "dist", "Vite app detected; building with `npm run build` and serving dist/ with nginx.")

	case pkg.has("react-scripts"):
		return staticPlan(FrameworkCRA, "build", "Create React App detected; serving build/ with nginx.")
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
