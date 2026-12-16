package models

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v2"
)

// RepositoryFileNames are the names of the file Polo looks for in an application's folder of its
// repository, the first found wins
var RepositoryFileNames = []string{"polo.yaml", "polo.yml"}

// RepositoryKeys are the options a repository's polo.yaml may set: how the sessions build, run and
// are reached, and which changes don't build a watched branch again (watch_ignore). The others
// (remote, credentials, paths, default_hosts, roles, the limits, the branches, recycle, fetch,
// runtime) stay with Polo's configuration
var RepositoryKeys = []string{"commands", "healthcheck", "warmup", "startup", "target", "port", "forwards", "headers", "helper", "host", "preserve_host", "watch_ignore"}

// ErrServerConfiguration is a polo.yaml that is a configuration of Polo itself (global:,
// applications:), as a repository may hold for a Polo of its own: it says nothing of the
// application, and is left out
var ErrServerConfiguration = errors.New("it is a configuration of Polo itself (global:, applications:), not this application's: left out")

// RepositoryConfiguration is what a repository's polo.yaml says of the application: it takes
// priority over the application's options and its branch rule's. Its commands run from the
// folder of the file
type RepositoryConfiguration struct {
	Commands     *Commands         `yaml:"commands"`
	Healthcheck  Healthcheck       `yaml:"healthcheck"`
	Warmup       *Warmups          `yaml:"warmup"`
	Startup      Startup           `yaml:"startup"`
	Target       string            `yaml:"target"`
	Port         PortConfiguration `yaml:"port"`
	Forwards     []Forward         `yaml:"forwards"`
	Headers      Headers           `yaml:"headers"`
	Helper       Helper            `yaml:"helper"`
	Host         string            `yaml:"host"`
	PreserveHost *bool             `yaml:"preserve_host"`
	// WatchIgnore, when the file sets it ([] included), replaces the application's: the watch
	// reads the one of the commit the session was built from (see Session.WatchIgnore)
	WatchIgnore []string `yaml:"watch_ignore"`
}

// RepositoryFile is the polo.yaml a session was checked out with: kept as written (the session is
// stored with it, and a restart reads it again)
type RepositoryFile struct {
	// Path is the file in the repository (Docs/reversenet/polo.yaml)
	Path    string `json:"path"`
	Content string `json:"content"`
}

// RepositoryFolder is the folder of an application whose polo.yaml Polo reads: the first of its
// paths as written (not as NormalizePaths sorts them), else the root of the repository ("").
// An application's configuration has it already: RepositoryPath.
func RepositoryFolder(paths []string) string {
	return FirstPath(paths)
}

// UsesRepositoryConfiguration tells whether the sessions take the polo.yaml of the repository
// (repository_configuration, true unless set to false)
func (c SharedConfiguration) UsesRepositoryConfiguration() bool {
	return c.RepositoryConfiguration == nil || *c.RepositoryConfiguration
}

// Parse reads the file: what it says of the application, and the problems that don't prevent that
// (an option Polo's configuration keeps, a key it does not know, a TCP forward). An error is a file
// Polo cannot take as it is (ErrServerConfiguration: one it leaves out)
func (f RepositoryFile) Parse() (*RepositoryConfiguration, []string, error) {
	return ParseRepositoryConfiguration([]byte(f.Content), path.Dir(f.Path))
}

// ParseRepositoryConfiguration reads a polo.yaml of folder (the commands run from there)
func ParseRepositoryConfiguration(content []byte, folder string) (*RepositoryConfiguration, []string, error) {
	warnings := []string{}
	var top yaml.MapSlice
	if err := yaml.Unmarshal(content, &top); err != nil {
		var typeErr *yaml.TypeError
		if errors.As(err, &typeErr) {
			return nil, warnings, errors.New("the file is not a mapping of options (commands:, healthcheck:…)")
		}
		return nil, warnings, err
	}
	allowed := yaml.MapSlice{}
	for _, item := range top {
		key, _ := item.Key.(string)
		switch {
		case key == "global" || key == "applications":
			return nil, warnings, ErrServerConfiguration
		case contains(RepositoryKeys, key):
			allowed = append(allowed, item)
		default:
			warnings = append(warnings, fmt.Sprintf("%s is not taken from the repository: Polo's configuration says it (ignored)", key))
		}
	}
	kept, err := yaml.Marshal(allowed)
	if err != nil {
		return nil, warnings, err
	}
	var configuration RepositoryConfiguration
	if err := yaml.Unmarshal(kept, &configuration); err != nil {
		var typeErr *yaml.TypeError
		if !errors.As(err, &typeErr) {
			return nil, warnings, err
		}
		for _, e := range typeErr.Errors {
			warnings = append(warnings, withoutLine(e)+" (ignored)")
		}
	}
	var strict RepositoryConfiguration
	if err := yaml.UnmarshalStrict(kept, &strict); err != nil {
		var typeErr *yaml.TypeError
		if errors.As(err, &typeErr) {
			for _, e := range typeErr.Errors {
				if strings.Contains(e, "not found in type") {
					warnings = append(warnings, withoutLine(e)+" (ignored)")
				}
			}
		}
	}
	if err := configuration.normalize(folder, func(format string, args ...interface{}) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}); err != nil {
		return nil, warnings, err
	}
	return &configuration, warnings, nil
}

// withoutLine is a decoding problem without its line: Polo decoded the file's options again, on
// lines of their own
func withoutLine(problem string) string {
	return lineOfProblem.ReplaceAllString(problem, "")
}

var lineOfProblem = regexp.MustCompile(`^line \d+: `)

// normalize checks the file as Polo checks an application, fills the same defaults, and has its
// commands run from folder
func (c *RepositoryConfiguration) normalize(folder string, warn func(string, ...interface{})) error {
	if c.Commands != nil {
		if len(c.Commands.Start) == 0 {
			return errors.New("commands.start (required with commands) not defined: the file's commands replace the application's, start and stop")
		}
		if c.Commands.Stop == nil {
			if !c.Commands.runsInBackground() {
				return errors.New("commands.stop (required) not defined; put the commands that stop the application, or start it with fire_and_forget")
			}
			c.Commands.Stop = []Command{}
		}
		for _, list := range [][]Command{c.Commands.Start, c.Commands.Stop, c.Commands.Clean} {
			for i := range list {
				list[i].WorkingDir = repositoryWorkingDir(folder, list[i].WorkingDir)
			}
		}
	}
	if len(c.Forwards) > 0 {
		valid := []Forward{}
		for i, forward := range c.Forwards {
			location := fmt.Sprintf("forwards[%d]", i)
			switch strings.ToLower(forward.Protocol) {
			case "tcp", "udp":
				// They open a port on Polo's host: Polo's configuration only
				warn("%s is a %s forward: it opens a port on Polo's host, which only Polo's configuration may (ignored)", location, strings.ToUpper(forward.Protocol))
				continue
			}
			normalized, err := normalizeForward(forward, location, warn)
			if err != nil {
				warn("%s (ignored)", err.Error())
				continue
			}
			valid = append(valid, normalized)
		}
		c.Forwards = valid
	}
	if err := c.Headers.Validate(); err != nil {
		warn("headers: %s (ignored)", err.Error())
		c.Headers = Headers{}
	}
	if c.WatchIgnore != nil {
		patterns, problems := NormalizeWatchIgnore(c.WatchIgnore)
		for _, problem := range problems {
			warn("watch_ignore: %s", problem)
		}
		// Set, even to nothing: it replaces the application's
		if patterns == nil {
			patterns = []string{}
		}
		c.WatchIgnore = patterns
	}
	validOnly := []string{}
	for i, pattern := range c.Helper.Injection.Only {
		if _, err := compilePattern(pattern); err != nil {
			warn("helper.injection.only[%d] is not a valid regex: %s (ignored)", i, err.Error())
			continue
		}
		validOnly = append(validOnly, pattern)
	}
	c.Helper.Injection.Only = validOnly
	c.Helper.Activity = normalizeHelperActivity(c.Helper.Activity, "helper", warn)
	if c.Warmup != nil {
		if c.Warmup.RetryInterval == 0 {
			c.Warmup.RetryInterval = 5
		} else if c.Warmup.RetryInterval == -1 {
			c.Warmup.RetryInterval = 0
		}
		for i, u := range c.Warmup.URLs {
			if u.Status == 0 {
				c.Warmup.URLs[i].Status = 200
			}
			if u.Method == "" {
				c.Warmup.URLs[i].Method = "GET"
			} else {
				c.Warmup.URLs[i].Method = strings.ToUpper(u.Method)
			}
			if u.Timeout <= 0 {
				c.Warmup.URLs[i].Timeout = 20
			}
		}
	}
	return nil
}

// repositoryWorkingDir is where a command of a polo.yaml of folder runs: the folder, or a
// folder relative to it (from the root of the session's checkout, as the application's commands)
func repositoryWorkingDir(folder string, workingDir string) string {
	if strings.HasPrefix(workingDir, "/") {
		return workingDir
	}
	joined := path.Join(folder, workingDir)
	if joined == "." {
		return ""
	}
	return "./" + joined
}

// ApplyRepository takes what a polo.yaml of the repository says over the configuration: its
// commands whole, the other options one by one, as a branch rule's
func (a *ApplicationConfiguration) ApplyRepository(repository *RepositoryConfiguration) {
	if repository == nil {
		return
	}
	a.OverrideWith(SharedConfiguration{
		Healthcheck:  repository.Healthcheck,
		Startup:      repository.Startup,
		Target:       repository.Target,
		Port:         repository.Port,
		Forwards:     repository.Forwards,
		Headers:      repository.Headers,
		Helper:       repository.Helper,
		Host:         repository.Host,
		PreserveHost: repository.PreserveHost,
	})
	if repository.Commands != nil {
		a.Commands = *repository.Commands
	}
	if repository.Warmup != nil {
		a.Warmup = *repository.Warmup
	}
	if repository.WatchIgnore != nil {
		a.WatchIgnore = repository.WatchIgnore
	}
}

// RepositoryManifests are the files of the repository whose changes always build a watched branch
// again, whatever watch_ignore lists: the polo.yaml (and polo.yml) of the application's folder,
// when the sessions take it. They say how the sessions build and run, and which changes the watch
// leaves: a commit that changes them is built, and the watch can read watch_ignore from the file
// of the session's commit, which is then the head's too.
func (a ApplicationConfiguration) RepositoryManifests() []string {
	if !a.UsesRepositoryConfiguration() {
		return nil
	}
	files := make([]string, 0, len(RepositoryFileNames))
	for _, name := range RepositoryFileNames {
		files = append(files, path.Join(a.RepositoryPath, name))
	}
	return files
}
