package detect

import (
	"bufio"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
)

var exposed = regexp.MustCompile(`(?im)^\s*EXPOSE\s+(\d+)`)

// docker builds the folder's Dockerfile, one image and one container per session
func docker(view *folderView, name string) found {
	port := "8080"
	evidence := []string{view.where("Dockerfile")}
	assumes := "the image serves on port 8080 (its Dockerfile EXPOSEs none)"
	if match := exposed.FindSubmatch(view.read("Dockerfile")); match != nil {
		port = string(match[1])
		evidence = append(evidence, "EXPOSE "+port)
		assumes = ""
	}
	image := fmt.Sprintf("polo/%s:{{name}}", slug(name, view.folder))
	container := fmt.Sprintf("polo-%s-{{name}}", slug(name, view.folder))
	return found{
		id: "dockerfile", title: "Dockerfile: an image and a container per session",
		description: "docker build, then docker run on 127.0.0.1 and the port Polo picks; stopping the session removes both.",
		evidence:    evidence, assumes: assumes,
		start: []Command{
			{Command: "docker build -t " + image + " .", Timeout: 1200},
			run(fmt.Sprintf("docker rm -f %s >/dev/null 2>&1; docker run -d --name %s -p 127.0.0.1:{{port}}:%s %s", container, container, port, image)),
		},
		stop: []Command{
			{Command: "docker rm -f " + container, ContinueOnError: true},
			{Command: "docker image rm " + image, ContinueOnError: true},
		},
		healthcheck: "/", timeout: 1800,
	}
}

// procfile runs the web process of a Procfile (Heroku's), told the port by PORT
func procfile(view *folderView) []found {
	scanner := bufio.NewScanner(bytes.NewReader(view.read("Procfile")))
	for scanner.Scan() {
		process, command, ok := strings.Cut(scanner.Text(), ":")
		if !ok || strings.TrimSpace(process) != "web" {
			continue
		}
		command = strings.ReplaceAll(strings.TrimSpace(command), "$PORT", "{{port}}")
		return []found{{
			id: "procfile", title: "Procfile: its web process",
			description: "The web process of the Procfile, told the port by PORT.",
			evidence:    []string{view.where("Procfile") + ": web: " + strings.TrimSpace(command)},
			assumes:     "what the process needs is installed already, or by a command you add before it",
			start:       []Command{fireAndForget(command, listening...)},
			healthcheck: "/", timeout: 600,
		}}
	}
	return nil
}

// moduleRoot is the folder of the go.mod of folder, or above it ("" when there is none: the
// root's is ".")
func moduleRoot(tree Tree, folder string) string {
	for current := folder; ; current = parent(current) {
		if content, _ := tree.Read(path.Join(current, "go.mod")); content != nil {
			if current == "" {
				return "."
			}
			return current
		}
		if current == "" {
			return ""
		}
	}
}

// golang builds the folder's main package and runs it, told the port by PORT
func golang(view *folderView) found {
	evidence := []string{}
	if view.has("go.mod") {
		evidence = append(evidence, view.where("go.mod"))
	} else {
		evidence = append(evidence, path.Join(moduleRoot(view.tree, view.folder), "go.mod")+" above it")
	}
	if view.has("main.go") {
		evidence = append(evidence, view.where("main.go"))
	}
	return found{
		id: "go", title: "Go: build the main package, then run it",
		description: "go build of the folder into .polo/server, run on the port Polo picks.",
		evidence:    evidence,
		assumes:     "the folder is a main package, and the server reads PORT (and HOST)",
		start: []Command{
			run("go build -o .polo/server ."),
			fireAndForget("./.polo/server", listening...),
		},
		healthcheck: "/", timeout: 600,
	}
}

// python runs Django, FastAPI or Flask in a virtual environment of the folder (uv's when it has
// uv.lock)
func python(view *folderView) []found {
	requirements := strings.ToLower(string(view.read("requirements.txt")) + string(view.read("pyproject.toml")))
	if requirements == "" && !view.has("manage.py") {
		return nil
	}
	evidence := []string{}
	var install []Command
	bin := func(tool string) string { return ".venv/bin/" + tool }
	switch {
	case view.has("uv.lock"):
		evidence = append(evidence, view.where("uv.lock"))
		install = []Command{run("uv sync --frozen")}
		bin = func(tool string) string { return "uv run " + tool }
	case view.has("requirements.txt"):
		evidence = append(evidence, view.where("requirements.txt"))
		install = []Command{run("python3 -m venv .venv"), run(".venv/bin/pip install -r requirements.txt")}
	case view.has("pyproject.toml"):
		evidence = append(evidence, view.where("pyproject.toml"))
		install = []Command{run("python3 -m venv .venv"), run(".venv/bin/pip install .")}
	default:
		install = []Command{}
	}
	entry := "main"
	if !view.has("main.py") && view.has("app.py") {
		entry = "app"
	}
	switch {
	case view.has("manage.py"):
		return []found{{
			id: "django", title: "Django: its development server",
			description: "manage.py runserver on the port Polo picks.",
			evidence:    append(evidence, view.where("manage.py")),
			start:       append(install, fireAndForget(bin("python")+" manage.py runserver 127.0.0.1:{{port}} --noreload")),
			healthcheck: "/", timeout: 600,
		}}
	case strings.Contains(requirements, "fastapi") || strings.Contains(requirements, "uvicorn"):
		return []found{{
			id: "fastapi", title: "FastAPI: uvicorn",
			description: "uvicorn serving the application on the port Polo picks.",
			evidence:    append(evidence, "fastapi or uvicorn in the requirements"),
			assumes:     fmt.Sprintf("the application is app, in %s.py", entry),
			start:       append(install, fireAndForget(bin("uvicorn")+" "+entry+":app --host 127.0.0.1 --port {{port}}")),
			healthcheck: "/", timeout: 600,
		}}
	case strings.Contains(requirements, "flask"):
		return []found{{
			id: "flask", title: "Flask: its development server",
			description: "flask run on the port Polo picks.",
			evidence:    append(evidence, "flask in the requirements"),
			assumes:     fmt.Sprintf("the application is in %s.py", entry),
			start:       append(install, fireAndForget(bin("flask")+" --app "+entry+" run --host 127.0.0.1 --port {{port}}")),
			healthcheck: "/", timeout: 600,
		}}
	}
	return nil
}

// rust builds and runs the crate, told the port by PORT
func rust(view *folderView) found {
	return found{
		id: "rust", title: "Rust: cargo build, then cargo run",
		description: "The release build of the crate, run on the port Polo picks.",
		evidence:    []string{view.where("Cargo.toml")},
		assumes:     "the crate has one binary, and the server reads PORT (and HOST)",
		start: []Command{
			{Command: "cargo build --release", Timeout: 1800},
			fireAndForget("cargo run --release", listening...),
		},
		healthcheck: "/", timeout: 2400,
	}
}

// ruby runs Rails, or a Rack application
func ruby(view *folderView) []found {
	install := run("bundle install")
	switch {
	case view.hasFolder("bin") && view.has("config.ru") && view.tree != nil && view.read("bin/rails") != nil:
		return []found{{
			id: "rails", title: "Rails: its server",
			description: "bin/rails server on the port Polo picks.",
			evidence:    []string{view.where("Gemfile"), view.where("bin/rails")},
			start:       []Command{install, fireAndForget("bin/rails server -b 127.0.0.1 -p {{port}}")},
			healthcheck: "/", timeout: 900,
		}}
	case view.has("config.ru"):
		return []found{{
			id: "rack", title: "Rack: rackup",
			description: "rackup serving config.ru on the port Polo picks.",
			evidence:    []string{view.where("Gemfile"), view.where("config.ru")},
			start:       []Command{install, fireAndForget("bundle exec rackup -o 127.0.0.1 -p {{port}}")},
			healthcheck: "/", timeout: 900,
		}}
	}
	return nil
}

// static serves the folder's files as they are
func static(view *folderView) found {
	return found{
		id: "static", title: "Static files",
		description: "The files of the folder as they are, served by Python's HTTP server.",
		evidence:    []string{view.where("index.html")},
		assumes:     "python3 on Polo's host",
		start:       []Command{fireAndForget("python3 -m http.server {{port}} --bind 127.0.0.1")},
		healthcheck: "/", timeout: 120,
	}
}
