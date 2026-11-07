package detect

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

type packageJSON struct {
	Name            string            `json:"name"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	PackageManager  string            `json:"packageManager"`
}

func (p packageJSON) dependency(name string) (string, bool) {
	if version, ok := p.Dependencies[name]; ok {
		return version, true
	}
	version, ok := p.DevDependencies[name]
	return version, ok
}

// manager is how the packages are installed, and the scripts and binaries run
type manager struct {
	name string
	// lock is where its lockfile is ("" without one)
	lock     string
	evidence string
}

func (m manager) install() string {
	switch m.name {
	case "pnpm":
		if m.lock == "" {
			return "pnpm install --ignore-scripts"
		}
		return "pnpm install --frozen-lockfile --ignore-scripts"
	case "yarn":
		return "yarn install --frozen-lockfile --ignore-scripts"
	case "yarn-berry":
		// Berry has no --ignore-scripts: skip-build leaves the packages' scripts out
		return "yarn install --immutable --mode=skip-build"
	case "bun":
		return "bun install --frozen-lockfile --ignore-scripts"
	}
	if m.lock == "" {
		return "npm install --ignore-scripts"
	}
	return "npm ci --ignore-scripts"
}

func (m manager) run(script string) string {
	switch m.name {
	case "pnpm":
		return "pnpm run " + script
	case "yarn", "yarn-berry":
		return "yarn run " + script
	case "bun":
		return "bun run " + script
	}
	return "npm run " + script
}

// exec runs a binary of the installed packages (never one downloaded for the occasion)
func (m manager) exec(binary string) string {
	switch m.name {
	case "pnpm":
		return "pnpm exec " + binary
	case "yarn", "yarn-berry":
		return "yarn run " + binary
	case "bun":
		return "bun run " + binary
	}
	return "npm exec --no -- " + binary
}

// lockfiles name the package manager of the folder that has them
var lockfiles = []struct{ file, manager string }{
	{"pnpm-lock.yaml", "pnpm"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"yarn.lock", "yarn"},
	{"package-lock.json", "npm"}, {"npm-shrinkwrap.json", "npm"},
}

// packageManager finds the package manager: a lockfile in the folder or above it (a workspace),
// else the packageManager of a package.json on the way, else npm
func packageManager(view *folderView, own packageJSON) manager {
	declared := own.PackageManager
	for folder := view.folder; ; folder = parent(folder) {
		entries, _ := view.tree.Entries(folder)
		names := map[string]bool{}
		for _, entry := range entries {
			names[entry.Name] = !entry.Folder
		}
		if declared == "" && folder != view.folder && names["package.json"] {
			var above packageJSON
			if content, _ := view.tree.Read(path.Join(folder, "package.json")); json.Unmarshal(content, &above) == nil {
				declared = above.PackageManager
			}
		}
		for _, lock := range lockfiles {
			if names[lock.file] {
				m := manager{name: lock.manager, lock: path.Join(folder, lock.file)}
				where := "in the folder"
				if folder != view.folder {
					where = "above it (a workspace)"
				}
				m.evidence = fmt.Sprintf("%s %s", m.lock, where)
				if m.name == "yarn" && (names[".yarnrc.yml"] || berry(declared)) {
					m.name = "yarn-berry"
				}
				return m
			}
		}
		if folder == "" {
			break
		}
	}
	if name, _, found := strings.Cut(declared, "@"); found {
		switch name {
		case "pnpm", "bun", "npm":
			return manager{name: name, evidence: "packageManager: " + declared}
		case "yarn":
			if berry(declared) {
				return manager{name: "yarn-berry", evidence: "packageManager: " + declared}
			}
			return manager{name: "yarn", evidence: "packageManager: " + declared}
		}
	}
	return manager{name: "npm", evidence: "no lockfile: npm"}
}

// berry tells whether a packageManager is yarn 2 or later
func berry(declared string) bool {
	version, found := strings.CutPrefix(declared, "yarn@")
	return found && !strings.HasPrefix(version, "1.")
}

func parent(folder string) string {
	if folder == "" {
		return ""
	}
	if dir := path.Dir(folder); dir != "." {
		return dir
	}
	return ""
}

// frameworks are the servers a dependency says the application has, the first found wins
var frameworks = []struct {
	dependency, id, title string
}{
	{"next", "next", "Next.js"},
	{"nuxt", "nuxt", "Nuxt"},
	{"astro", "astro", "Astro"},
	{"@sveltejs/kit", "sveltekit", "SvelteKit"},
	{"@react-router/dev", "react-router", "React Router"},
	{"@remix-run/dev", "remix", "Remix"},
	{"vite", "vite", "Vite"},
}

func node(view *folderView) []found {
	var pkg packageJSON
	if err := json.Unmarshal(view.read("package.json"), &pkg); err != nil {
		return []found{{
			id: "node", title: "Node", description: "package.json could not be read: " + err.Error(),
			evidence: []string{view.where("package.json")},
		}}
	}
	m := packageManager(view, pkg)
	install := run(m.install())
	build := []Command{install}
	seen := []string{m.evidence}
	if script, ok := pkg.Scripts["build"]; ok {
		build = append(build, run(m.run("build")))
		seen = append(seen, "scripts.build: "+script)
	}
	evidence := func(more ...string) []string {
		return append(append([]string{}, more...), seen...)
	}
	results := []found{}
	for _, framework := range frameworks {
		version, ok := pkg.dependency(framework.dependency)
		if !ok {
			continue
		}
		depends := fmt.Sprintf("package.json depends on %s %s", framework.dependency, version)
		switch framework.id {
		case "next":
			results = append(results, found{
				id: "next", title: "Next.js: build, then next start",
				description: "The production server of Next.js, on the port Polo picks.",
				evidence:    evidence(depends),
				start:       append(append([]Command{}, build...), fireAndForget(m.exec("next start -H 127.0.0.1 -p {{port}}"))),
				healthcheck: "/", timeout: 900,
			})
		case "nuxt":
			results = append(results, found{
				id: "nuxt", title: "Nuxt: build, then its Node server",
				description: "The server Nuxt builds in .output/, on the port Polo picks.",
				evidence:    evidence(depends),
				start:       append(append([]Command{}, build...), fireAndForget("node .output/server/index.mjs", listening...)),
				healthcheck: "/", timeout: 900,
			})
		case "astro":
			results = append(results, found{
				id: "astro", title: "Astro: build, then astro preview",
				description: "The built site, served by Astro's preview server.",
				evidence:    evidence(depends),
				assumes:     "a static site, or an adapter whose preview serves it",
				start:       append(append([]Command{}, build...), fireAndForget(m.exec("astro preview --host 127.0.0.1 --port {{port}}"))),
				healthcheck: "/", timeout: 600,
			})
		case "sveltekit":
			results = append(results, found{
				id: "sveltekit", title: "SvelteKit: build, then vite preview",
				description: "The built application, served by Vite's preview server.",
				evidence:    evidence(depends),
				start:       append(append([]Command{}, build...), fireAndForget(m.exec("vite preview --host 127.0.0.1 --port {{port}} --strictPort"))),
				healthcheck: "/", timeout: 600,
			})
		case "react-router", "remix":
			results = append(results, found{
				id: framework.id, title: framework.title + ": build, then its start script",
				description: "The server the start script runs, told the port by PORT.",
				evidence:    evidence(depends, "scripts.start: "+pkg.Scripts["start"]),
				assumes:     "the start script serves the build (react-router-serve, remix-serve) and reads PORT",
				start:       append(append([]Command{}, build...), fireAndForget(m.run("start"), listening...)),
				healthcheck: "/", timeout: 600,
			})
		case "vite":
			results = append(results, found{
				id: "vite", title: "Vite: build, then vite preview",
				description: "The built files, served by Vite's preview server: what visitors would get.",
				evidence:    evidence(depends),
				start:       append(append([]Command{}, build...), fireAndForget(m.exec("vite preview --host 127.0.0.1 --port {{port}} --strictPort"))),
				healthcheck: "/", timeout: 600,
			}, found{
				id: "vite-dev", title: "Vite dev server",
				description: "Vite's development server, with hot reload: quicker to start, not what visitors would get.",
				evidence:    []string{depends, m.evidence},
				start:       []Command{install, fireAndForget(m.exec("vite --host 127.0.0.1 --port {{port}} --strictPort"))},
				healthcheck: "/", timeout: 600,
			})
		}
		break
	}
	if script, ok := pkg.Scripts["start"]; ok && len(results) == 0 {
		results = append(results, found{
			id: "node-start", title: "Its start script",
			description: "What the package's start script runs, told the port by PORT.",
			evidence:    evidence("scripts.start: " + script),
			assumes:     "the server reads PORT (and HOST)",
			start:       append(append([]Command{}, build...), fireAndForget(m.run("start"), listening...)),
			healthcheck: "/", timeout: 600,
		})
	}
	if script, ok := pkg.Scripts["dev"]; ok && len(results) == 0 {
		results = append(results, found{
			id: "node-dev", title: "Its dev script",
			description: "What the package's dev script runs, told the port by PORT.",
			evidence:    evidence("scripts.dev: " + script),
			assumes:     "the server reads PORT (and HOST)",
			start:       []Command{install, fireAndForget(m.run("dev"), listening...)},
			healthcheck: "/", timeout: 600,
		})
	}
	return results
}
