package detect

import (
	"path"
	"sort"
	"strings"
	"testing"
)

// memoryTree is a branch of files
type memoryTree map[string]string

func (m memoryTree) Entries(folder string) ([]Entry, error) {
	seen := map[string]Entry{}
	for file := range m {
		rest := file
		if folder != "" {
			var found bool
			if rest, found = strings.CutPrefix(file, folder+"/"); !found {
				continue
			}
		}
		name, below, isFolder := strings.Cut(rest, "/")
		_ = below
		seen[name] = Entry{Name: name, Folder: isFolder}
	}
	entries := []Entry{}
	for _, entry := range seen {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func (m memoryTree) Read(file string) ([]byte, error) {
	if content, ok := m[path.Clean(file)]; ok {
		return []byte(content), nil
	}
	return nil, nil
}

func ids(presets []Preset) string {
	list := []string{}
	for _, preset := range presets {
		list = append(list, preset.ID)
	}
	return strings.Join(list, ",")
}

func commands(list []Command) string {
	lines := []string{}
	for _, command := range list {
		lines = append(lines, command.WorkingDir+" $ "+command.Command)
	}
	return strings.Join(lines, "\n")
}

// The Re:verse docs: one pnpm workspace in Docs/, a Vite guide in each folder
func TestAViteGuideOfAPnpmWorkspace(t *testing.T) {
	tree := memoryTree{
		"Docs/package.json":            `{"name": "reverse-docs", "packageManager": "pnpm@11.12.0"}`,
		"Docs/pnpm-lock.yaml":          "lockfileVersion: '9.0'\n",
		"Docs/pnpm-workspace.yaml":     "packages: ['*']\n",
		"Docs/reversenet/package.json": `{"name": "reversenet", "scripts": {"build": "tsc --noEmit -p tsconfig.json && vite build"}, "devDependencies": {"vite": "catalog:"}}`,
		"Docs/reversenet/index.html":   "<html></html>",
	}
	presets, err := Presets(tree, "Docs/reversenet", "reverse - viz - 04 reversenet")
	if err != nil {
		t.Fatal(err)
	}
	if ids(presets) != "vite,vite-dev" {
		t.Fatalf("presets = %s", ids(presets))
	}
	want := `./Docs/reversenet $ pnpm install --frozen-lockfile --ignore-scripts
./Docs/reversenet $ pnpm run build
./Docs/reversenet $ pnpm exec vite preview --host 127.0.0.1 --port {{port}} --strictPort`
	if got := commands(presets[0].Configuration.Commands.Start); got != want {
		t.Errorf("start commands:\n%s\nwant:\n%s", got, want)
	}
	if !presets[0].Configuration.Commands.Start[2].FireAndForget || presets[0].Configuration.Commands.Stop != nil {
		t.Errorf("the server is not fire_and_forget, or has stop commands: %+v", presets[0].Configuration.Commands)
	}
	evidence := strings.Join(presets[0].Evidence, "\n")
	for _, want := range []string{"package.json depends on vite catalog:", "Docs/pnpm-lock.yaml above it (a workspace)", "scripts.build: tsc --noEmit"} {
		if !strings.Contains(evidence, want) {
			t.Errorf("evidence lacks %q:\n%s", want, evidence)
		}
	}
	file := presets[0].RepositoryFile
	if !strings.HasPrefix(file, "# Docs/reversenet/polo.yaml\n") || strings.Contains(file, "working_dir") || !strings.Contains(file, "fire_and_forget: true") {
		t.Errorf("as a polo.yaml:\n%s", file)
	}
}

func TestPresetsOfOtherFolders(t *testing.T) {
	cases := []struct {
		name   string
		tree   memoryTree
		folder string
		want   string
		check  func(t *testing.T, presets []Preset)
	}{
		{"next with npm", memoryTree{"package.json": `{"dependencies": {"next": "15.1.0"}, "scripts": {"build": "next build", "start": "next start"}}`, "package-lock.json": "{}"}, "", "next",
			func(t *testing.T, presets []Preset) {
				start := commands(presets[0].Configuration.Commands.Start)
				if !strings.Contains(start, " $ npm ci --ignore-scripts") || !strings.Contains(start, "npm exec --no -- next start -H 127.0.0.1 -p {{port}}") {
					t.Errorf("start:\n%s", start)
				}
			}},
		{"yarn berry", memoryTree{"web/package.json": `{"scripts": {"start": "node server.js"}}`, "yarn.lock": "", ".yarnrc.yml": ""}, "web", "node-start",
			func(t *testing.T, presets []Preset) {
				if start := commands(presets[0].Configuration.Commands.Start); !strings.Contains(start, "yarn install --immutable --mode=skip-build") {
					t.Errorf("start:\n%s", start)
				}
				if env := presets[0].Configuration.Commands.Start[1].Environment; strings.Join(env, " ") != "HOST=127.0.0.1 PORT={{port}}" {
					t.Errorf("environment = %v", env)
				}
			}},
		{"dockerfile", memoryTree{"api/Dockerfile": "FROM nginx\nEXPOSE 3000\n"}, "api", "dockerfile",
			func(t *testing.T, presets []Preset) {
				start := commands(presets[0].Configuration.Commands.Start)
				if !strings.Contains(start, "./api $ docker build -t polo/shop-api:{{name}} .") || !strings.Contains(start, "-p 127.0.0.1:{{port}}:3000 polo/shop-api:{{name}}") {
					t.Errorf("start:\n%s", start)
				}
				if len(presets[0].Configuration.Commands.Stop) != 2 {
					t.Errorf("stop = %+v", presets[0].Configuration.Commands.Stop)
				}
			}},
		{"static", memoryTree{"site/index.html": "<html>"}, "site", "static", nil},
		{"go in a module above", memoryTree{"go.mod": "module x\n", "cmd/server/main.go": "package main"}, "cmd/server", "go", nil},
		{"django", memoryTree{"manage.py": "", "requirements.txt": "Django==5\n"}, "", "django", nil},
		{"fastapi with uv", memoryTree{"pyproject.toml": "dependencies = [\"fastapi\"]", "uv.lock": "", "app.py": ""}, "", "fastapi",
			func(t *testing.T, presets []Preset) {
				if start := commands(presets[0].Configuration.Commands.Start); !strings.Contains(start, "uv run uvicorn app:app --host 127.0.0.1 --port {{port}}") {
					t.Errorf("start:\n%s", start)
				}
			}},
		{"procfile", memoryTree{"Procfile": "web: bundle exec puma -p $PORT\nworker: sidekiq\n"}, "", "procfile",
			func(t *testing.T, presets []Preset) {
				if command := presets[0].Configuration.Commands.Start[0].Command; command != "bundle exec puma -p {{port}}" {
					t.Errorf("command = %q", command)
				}
			}},
		{"nothing known", memoryTree{"README.md": "hello"}, "", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			presets, err := Presets(c.tree, c.folder, "Shop API")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(ids(presets), c.want) || (c.want == "" && len(presets) > 0) {
				t.Fatalf("presets = %q, want %q first", ids(presets), c.want)
			}
			if c.check != nil {
				c.check(t, presets)
			}
		})
	}
}
