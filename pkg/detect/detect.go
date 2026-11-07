// Package detect suggests how an application builds and runs, from the files of its folder in
// the repository: the presets the administration's Detect offers. Nothing is run: it reads
// package.json, lockfiles, Dockerfile, go.mod… and writes the commands that usually fit them,
// with what it found and what it takes for granted.
package detect

import (
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v2"
)

// Tree is a branch of the repository: the entries of a folder ("" the root), and a file (nil
// when it is not there)
type Tree interface {
	Entries(folder string) ([]Entry, error)
	Read(file string) ([]byte, error)
}

// Entry is a file or a folder
type Entry struct {
	Name   string
	Folder bool
}

// Preset is a way to build and run the application
type Preset struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Evidence is what Polo found that suggests it
	Evidence []string `json:"evidence"`
	// Assumes is what it takes for granted ("" when nothing)
	Assumes string `json:"assumes,omitempty"`
	// Configuration is the options, as the configuration files write them: the commands run
	// from the root of the repository (working_dir: the folder)
	Configuration Recipe `json:"configuration"`
	// RepositoryFile is the same as a polo.yaml of the folder (its commands run from there)
	RepositoryFile string `json:"repositoryFile"`
}

// Recipe is what a preset sets
type Recipe struct {
	Commands    Commands     `json:"commands" yaml:"commands"`
	Healthcheck *Healthcheck `json:"healthcheck,omitempty" yaml:"healthcheck,omitempty"`
	Startup     *Startup     `json:"startup,omitempty" yaml:"startup,omitempty"`
}

type Commands struct {
	Start []Command `json:"start" yaml:"start"`
	Stop  []Command `json:"stop" yaml:"stop,omitempty"`
}

type Command struct {
	Command         string   `json:"command" yaml:"command"`
	WorkingDir      string   `json:"working_dir,omitempty" yaml:"working_dir,omitempty"`
	Environment     []string `json:"environment,omitempty" yaml:"environment,omitempty"`
	Timeout         int      `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	ContinueOnError bool     `json:"continue_on_error,omitempty" yaml:"continue_on_error,omitempty"`
	FireAndForget   bool     `json:"fire_and_forget,omitempty" yaml:"fire_and_forget,omitempty"`
}

type Healthcheck struct {
	URL           string  `json:"url" yaml:"url"`
	RetryInterval float32 `json:"retry_interval" yaml:"retry_interval"`
	MaxRetries    int     `json:"max_retries" yaml:"max_retries"`
}

type Startup struct {
	Timeout int `json:"timeout" yaml:"timeout"`
}

// listening is how a server is told where to listen: Polo picks the port
var listening = []string{"HOST=127.0.0.1", "PORT={{port}}"}

// folderView is the tree seen from the application's folder
type folderView struct {
	tree   Tree
	folder string
	// files and folders directly in the folder
	files   map[string]bool
	folders map[string]bool
}

func (v *folderView) has(name string) bool       { return v.files[name] }
func (v *folderView) hasFolder(name string) bool { return v.folders[name] }

func (v *folderView) read(name string) []byte {
	content, _ := v.tree.Read(path.Join(v.folder, name))
	return content
}

// where is a file of the folder as the evidence names it
func (v *folderView) where(name string) string {
	return path.Join(v.folder, name)
}

// Presets are the ways the folder of the repository ("" its root) seems to build and run, the
// most likely first; name is the application's (for the names of images and containers)
func Presets(tree Tree, folder string, name string) ([]Preset, error) {
	folder = strings.Trim(folder, "/")
	entries, err := tree.Entries(folder)
	if err != nil {
		return nil, err
	}
	view := &folderView{tree: tree, folder: folder, files: map[string]bool{}, folders: map[string]bool{}}
	for _, entry := range entries {
		if entry.Folder {
			view.folders[entry.Name] = true
		} else {
			view.files[entry.Name] = true
		}
	}
	found := []found{}
	if view.has("package.json") {
		found = append(found, node(view)...)
	}
	if view.has("Dockerfile") {
		found = append(found, docker(view, name))
	}
	if view.has("Procfile") {
		found = append(found, procfile(view)...)
	}
	if view.has("go.mod") || (view.has("main.go") && moduleRoot(tree, folder) != "") {
		found = append(found, golang(view))
	}
	found = append(found, python(view)...)
	if view.has("Cargo.toml") {
		found = append(found, rust(view))
	}
	if view.has("Gemfile") {
		found = append(found, ruby(view)...)
	}
	if view.has("index.html") && !view.has("package.json") {
		found = append(found, static(view))
	}
	presets := make([]Preset, 0, len(found))
	for _, f := range found {
		presets = append(presets, f.preset(folder))
	}
	return presets, nil
}

// found is a preset as the rules write it: commands from the folder
type found struct {
	id, title, description string
	evidence               []string
	assumes                string
	start, stop            []Command
	healthcheck            string
	timeout                int
}

func (f found) preset(folder string) Preset {
	recipe := Recipe{Commands: Commands{Start: f.start, Stop: f.stop}}
	if f.healthcheck != "" {
		recipe.Healthcheck = &Healthcheck{URL: f.healthcheck, RetryInterval: 2, MaxRetries: 30}
	}
	if f.timeout > 0 {
		recipe.Startup = &Startup{Timeout: f.timeout}
	}
	file, _ := yaml.Marshal(recipe)
	inConfiguration := recipe
	inConfiguration.Commands = Commands{Start: fromRoot(folder, f.start), Stop: fromRoot(folder, f.stop)}
	return Preset{
		ID: f.id, Title: f.title, Description: f.description, Evidence: f.evidence, Assumes: f.assumes,
		Configuration:  inConfiguration,
		RepositoryFile: "# " + path.Join(folder, "polo.yaml") + "\n" + string(file),
	}
}

// fromRoot has commands written for the folder run from the root of the repository
func fromRoot(folder string, commands []Command) []Command {
	if commands == nil {
		return nil
	}
	moved := make([]Command, len(commands))
	for i, command := range commands {
		moved[i] = command
		if folder == "" || strings.HasPrefix(command.WorkingDir, "/") {
			continue
		}
		moved[i].WorkingDir = "./" + path.Join(folder, command.WorkingDir)
	}
	return moved
}

// slug is a name for images and containers: lower case letters, digits and dashes
func slug(name string, folder string) string {
	if name == "" {
		name = path.Base(folder)
	}
	name = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if name == "" || name == "." {
		return "app"
	}
	return name
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func fireAndForget(command string, environment ...string) Command {
	return Command{Command: command, FireAndForget: true, Environment: environment}
}

func run(command string) Command {
	return Command{Command: command}
}
