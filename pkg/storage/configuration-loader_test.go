package storage

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

func TestParseConfigurationWarnsAboutUnknownKeys(t *testing.T) {
	root, warnings, err := ParseConfiguration([]byte(`
applications:
  - name: app
    remote: https://example.com/repo.git
    healthcheck:
      retry_timeout: 20
    commands:
      start: [{command: "echo"}]
      stop: [{command: "echo"}]
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(root.ApplicationConfigurations) != 1 || root.ApplicationConfigurations[0].Name != "app" {
		t.Fatalf("applications = %+v", root.ApplicationConfigurations)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "retry_timeout") {
		t.Fatalf("warnings = %q", warnings)
	}
}

func TestParseConfigurationKeepsSkippingValuesOfTheWrongType(t *testing.T) {
	root, warnings, err := ParseConfiguration([]byte(`
global:
  port: not-a-number
  max_concurrent_sessions: 3
`))
	if err != nil {
		t.Fatalf("a value of the wrong type should not prevent loading: %v", err)
	}
	if root.Global.MaxConcurrentSessions != 3 || root.Global.Port != 0 {
		t.Fatalf("global = %+v", root.Global)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cannot unmarshal") {
		t.Fatalf("warnings = %q", warnings)
	}
}

// Regression: syntax errors were logged and the half-parsed configuration used (K4)
func TestParseConfigurationRejectsSyntaxErrors(t *testing.T) {
	_, _, err := ParseConfiguration([]byte("applications:\n  - name: app\n   remote: x\n"))
	if err == nil {
		t.Fatal("expected a syntax error")
	}
}

// The configuration files of the repository are examples people copy: they load as they are,
// with no warning (a misspelled key, retry_timeout, did nothing in them)
func TestTheExampleConfigurationsLoadWithoutWarnings(t *testing.T) {
	builder := models.NewApplicationBuilder(func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard())
	for _, file := range []string{"../../examples/example-configuration.yml", "../../testserver.yml"} {
		root, warnings, invalid, err := ReadConfiguration(file, builder)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if len(warnings) != 0 || len(invalid) != 0 {
			t.Errorf("%s: warnings = %q, invalid = %v", file, warnings, invalid)
		}
		if len(root.ApplicationConfigurations) == 0 {
			t.Errorf("%s: no applications", file)
		}
	}
}

// folderEnvironment is the environment of a Polo whose executable folder (POLO_CWD) is folder
type folderEnvironment struct {
	testEnvironment
	folder string
}

func (e *folderEnvironment) GetExecutableFolder() string { return e.folder }

// loadFiles writes files (name: content) in a folder of their own and loads them as Polo does at
// startup, returning the configuration, the names of the applications loaded and the log
func loadFiles(t *testing.T, files map[string]string) (*models.RootConfiguration, []string, string, string) {
	t.Helper()
	folder := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	logger := logging.New(&log, slog.LevelInfo)
	builder := models.NewApplicationBuilder(func() utils.RWLocker { return &sync.RWMutex{} }, logger)
	environment := &folderEnvironment{folder: folder}
	root, applications := unmarshalConfigurations(getYamlFiles(folder, logger), builder, logger, environment)
	names := []string{}
	for _, application := range applications {
		names = append(names, application.GetConfiguration().Name)
	}
	return root, names, log.String(), folder
}

const validApplication = `
  - name: %s
    remote: https://example.com/%s.git
    commands:
      start: [{command: "true"}]
      stop: [{command: "true"}]
`

// Regression: an application that failed validation dropped its whole file, global: included,
// so that with a single polo.yml Polo started with the defaults and no application
func TestAnInvalidApplicationIsLeftOutAlone(t *testing.T) {
	root, names, log, folder := loadFiles(t, map[string]string{"polo.yml": `
global:
  port: 7001
applications:` + fmt.Sprintf(validApplication, "web", "web") + `
  - name: broken
    commands:
      start: [{command: "true"}]
      stop: [{command: "true"}]
  - remote: https://example.com/nameless.git
` + fmt.Sprintf(validApplication, "api", "api")})

	if root.Global.Port != 7001 {
		t.Errorf("global.port = %d, want 7001 (the global section of the file)", root.Global.Port)
	}
	if strings.Join(names, ",") != "web,api" {
		t.Errorf("applications = %v, want web and api", names)
	}
	file := filepath.Join(folder, "polo.yml")
	for _, want := range []string{
		"Configuration file " + file + ": application broken left out: application.remote (required) not defined",
		"Configuration file " + file + ": application #3 left out: application.name (required) not defined",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
}

// An application whose forwards don't compile (checked when it is built) is left out alone too
func TestAnApplicationThatCannotBeBuiltIsLeftOutAlone(t *testing.T) {
	_, names, log, _ := loadFiles(t, map[string]string{"polo.yml": `
applications:` + fmt.Sprintf(validApplication, "web", "web") + `
  - name: forwards
    remote: https://example.com/forwards.git
    forwards:
      - pattern: "(unclosed"
        to: /x
    commands:
      start: [{command: "true"}]
      stop: [{command: "true"}]
`})
	if strings.Join(names, ",") != "web" {
		t.Errorf("applications = %v, want web", names)
	}
	if !strings.Contains(log, "application forwards left out") {
		t.Errorf("the log does not name the application left out:\n%s", log)
	}
}

// Polo read the .yml files only: the .yaml ones are configurations too. The YAML files that are
// not Polo's (pnpm-lock.yaml, next to Polo in development) are skipped with a line, not warnings
func TestYamlFilesAreReadToo(t *testing.T) {
	_, names, log, folder := loadFiles(t, map[string]string{
		"a.yml":          "applications:" + fmt.Sprintf(validApplication, "web", "web"),
		"b.yaml":         "applications:" + fmt.Sprintf(validApplication, "api", "api"),
		"c.txt":          "applications:" + fmt.Sprintf(validApplication, "txt", "txt"),
		"pnpm-lock.yaml": "lockfileVersion: '9.0'\nimporters: {}\n",
	})
	if strings.Join(names, ",") != "web,api" {
		t.Errorf("applications = %v, want web and api", names)
	}
	if !strings.Contains(log, "Skipped "+filepath.Join(folder, "pnpm-lock.yaml")) {
		t.Errorf("the log does not say pnpm-lock.yaml was skipped:\n%s", log)
	}
	if strings.Contains(log, "lockfileVersion") || strings.Contains(log, "WARN") {
		t.Errorf("warnings about a file that is not a configuration:\n%s", log)
	}
}

// A file is read once, even when both folders are one or a link leads to it
func TestEachFileIsReadOnce(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "polo.yml"), []byte("applications:"+fmt.Sprintf(validApplication, "web", "web")), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(folder, "polo.yml"), filepath.Join(folder, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	previous := configurationFolder
	configurationFolder = folder
	t.Cleanup(func() { configurationFolder = previous })

	builder := models.NewApplicationBuilder(func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard())
	_, applications := LoadConfigurations(&folderEnvironment{folder: folder}, builder, logging.Discard())
	if len(applications) != 1 {
		t.Errorf("%d applications loaded, want 1", len(applications))
	}
}

// Of several global sections the last one read applies, as before, but no longer silently
func TestSeveralGlobalSectionsAreWarnedAbout(t *testing.T) {
	root, _, log, folder := loadFiles(t, map[string]string{
		"a.yml":  "global:\n  port: 7001\n  max_concurrent_sessions: 3\n",
		"b.yaml": "global:\n  port: 7002\n",
		"c.yml":  "applications:" + fmt.Sprintf(validApplication, "web", "web"),
	})
	if root.Global.Port != 7002 || root.Global.MaxConcurrentSessions != 10 {
		t.Errorf("global = port %d, max_concurrent_sessions %d; want b.yaml's whole (7002, the default 10)",
			root.Global.Port, root.Global.MaxConcurrentSessions)
	}
	a, b := filepath.Join(folder, "a.yml"), filepath.Join(folder, "b.yaml")
	want := "global: is in 2 files (" + a + ", " + b + "): it does not merge, the last one read (" + b + ") replaces the others whole"
	if !strings.Contains(log, want) {
		t.Errorf("the log lacks %q:\n%s", want, log)
	}

	_, _, log, _ = loadFiles(t, map[string]string{"a.yml": "global:\n  port: 7001\n", "c.yml": "applications:" + fmt.Sprintf(validApplication, "web", "web")})
	if strings.Contains(log, "does not merge") {
		t.Errorf("a warning about a single global section:\n%s", log)
	}
}

// Regression: a relative sessions_folder was relative to the working directory, / under launchd.
// It is in Polo's folder (POLO_CWD, else the executable's), as the default one and polo.db,
// whichever folder the file setting it is in (/etc/polo is read-only in the image)
func TestARelativeSessionsFolderIsInPolosFolder(t *testing.T) {
	builder := models.NewApplicationBuilder(func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard())
	load := func(t *testing.T, global string, inConfigurationFolder bool) (string, string) {
		t.Helper()
		poloFolder, otherFolder := t.TempDir(), t.TempDir()
		folder := poloFolder
		if inConfigurationFolder {
			folder = otherFolder
		}
		if err := os.WriteFile(filepath.Join(folder, "polo.yml"), []byte(global), 0644); err != nil {
			t.Fatal(err)
		}
		previous := configurationFolder
		configurationFolder = otherFolder
		t.Cleanup(func() { configurationFolder = previous })
		root, _ := LoadConfigurations(&folderEnvironment{folder: poloFolder}, builder, logging.Discard())
		return root.Global.SessionsFolder, poloFolder
	}

	for _, inConfigurationFolder := range []bool{false, true} {
		got, poloFolder := load(t, "global:\n  sessions_folder: ./data/sessions\n", inConfigurationFolder)
		if want := filepath.Join(poloFolder, "data", "sessions"); got != want {
			t.Errorf("in the configuration folder: %v; sessions_folder = %q, want %q", inConfigurationFolder, got, want)
		}
	}
	absolute := filepath.Join(t.TempDir(), "sessions")
	if got, _ := load(t, "global:\n  sessions_folder: "+absolute+"\n", false); got != absolute {
		t.Errorf("sessions_folder = %q, want %q (absolute, as it is)", got, absolute)
	}
	if got, poloFolder := load(t, "global:\n  port: 7001\n", false); got != filepath.Join(poloFolder, ".sessions") {
		t.Errorf("default sessions_folder = %q, want %q", got, filepath.Join(poloFolder, ".sessions"))
	}
}

// Migration from v1: a relative sessions_folder that v1 put in the working directory stays in use
// while Polo's folder has none, with a warning; once moved (or with one in Polo's folder), Polo's
func TestASessionsFolderOfV1InTheWorkingDirectoryStaysInUse(t *testing.T) {
	poloFolder, workingDirectory := t.TempDir(), t.TempDir()
	t.Chdir(workingDirectory)
	var log strings.Builder
	logger := logging.New(&log, slog.LevelInfo)
	if got := sessionsFolder(".sessions", poloFolder, logger); got != filepath.Join(poloFolder, ".sessions") {
		t.Fatalf("nothing in the working directory: %s", got)
	}
	if err := os.Mkdir(filepath.Join(workingDirectory, ".sessions"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := sessionsFolder(".sessions", poloFolder, logger); got != filepath.Join(workingDirectory, ".sessions") || !strings.Contains(log.String(), "before v2") {
		t.Fatalf("v1's folder: %s\n%s", got, log.String())
	}
	if err := os.Mkdir(filepath.Join(poloFolder, ".sessions"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := sessionsFolder(".sessions", poloFolder, logger); got != filepath.Join(poloFolder, ".sessions") {
		t.Fatalf("moved: %s", got)
	}
}
