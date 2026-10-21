//go:build !windows

package polotest

import (
	"fmt"
	"strings"
)

// BuildScript is the build.sh of the test repositories: it prints a few lines,
// and fails when the commit contains a file named FAIL
const BuildScript = `#!/bin/sh
echo "build: installing dependencies"
echo "build: compiling $(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
if [ -f FAIL ]; then
  echo "build: failing on purpose" >&2
  exit 1
fi
echo "build: done"
`

// App describes an application of the configuration
type App struct {
	Name      string
	Remote    string
	IsDefault bool
	// TestappFlags are added to the command line of the test application
	TestappFlags string
	// ExtraCommands run after build.sh, before the test application starts
	ExtraCommands []string
	// StartHealthchecking marks the command starting the test application (start_healthchecking):
	// the server, for recycle.replace: stop_first
	StartHealthchecking bool
	// Extra is YAML added to the application, written as if at the top level
	// (it gets indented)
	Extra string
}

// YAML returns the application as an item of the "applications:" list.
// Its sessions run build.sh, then start the test application in the background
// (passing its pid as the testapp_pid variable), and kill it on stop.
func (a App) YAML(testapp string) string {
	lines := []string{
		fmt.Sprintf("  - name: %s", a.Name),
		fmt.Sprintf("    remote: %s", a.Remote),
		fmt.Sprintf("    is_default: %v", a.IsDefault),
		"    target: http://127.0.0.1:{{port}}",
		"    healthcheck:",
		"      url: /health",
		"      retry_interval: 1",
		"      max_retries: 10",
		"    startup:",
		"      timeout: 60",
		"    commands:",
		"      start:",
		"        - command: ./build.sh",
	}
	for _, command := range a.ExtraCommands {
		lines = append(lines, fmt.Sprintf("        - command: '%s'", strings.ReplaceAll(command, "'", "''")))
	}
	lines = append(lines,
		// The test application detaches itself: with advanced_terminal_output the command
		// runs in a pseudo-terminal, whose hangup kills what is still attached to it
		fmt.Sprintf(`        - command: %s -detach -log testapp.log -port {{port}} -label {{name}} -ppid $PPID %s`, testapp, a.TestappFlags),
	)
	if a.StartHealthchecking {
		lines = append(lines, "          start_healthchecking: true")
	}
	lines = append(lines,
		"      stop:",
		"        - command: kill {{testapp_pid}}",
		"          continue_on_error: true",
	)
	if a.Extra != "" {
		for _, line := range strings.Split(strings.TrimRight(a.Extra, "\n"), "\n") {
			lines = append(lines, "    "+line)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// Configuration returns a whole configuration: the global section (with extra lines)
// and the applications
func Configuration(port int, home string, testapp string, globalExtra []string, apps ...App) string {
	var b strings.Builder
	b.WriteString(GlobalConfiguration(port, home, globalExtra...))
	b.WriteString("applications:\n")
	for _, app := range apps {
		b.WriteString(app.YAML(testapp))
	}
	return b.String()
}
