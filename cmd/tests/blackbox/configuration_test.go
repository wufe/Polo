//go:build !windows

package blackbox

import (
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

// startWith starts Polo with the configuration configure returns (the files it writes in home
// are read too) and waits for the applications named ready
func startWith(t *testing.T, configure func(port int, home string, testapp string, remote string) string, ready ...string) *env {
	t.Helper()
	_, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{"build.sh": polotest.BuildScript, "README.md": "test repository\n"})
	polo := polotest.Start(t, func(port int, home string) string {
		return configure(port, home, testapp, repo.Path)
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	for _, name := range ready {
		e.waitForApp(name)
	}
	return e
}

// An application that fails validation is left out alone: the global section of its file
// (the port Polo listens on, here) and the other applications still load
func TestAnInvalidApplicationLeavesTheRestOfItsFileLoaded(t *testing.T) {
	t.Parallel()
	// Against v1 Polo would listen on the default port, where the harness does not look
	fixedSince(t, "v1 drops the whole file of an invalid application, global: included")
	e := startWith(t, func(port int, home string, testapp string, remote string) string {
		return polotest.Configuration(port, home, testapp, nil,
			polotest.App{Name: "broken", Remote: ""},
			polotest.App{Name: "app", Remote: remote, IsDefault: true})
	}, "app")
	if e.application("broken") != nil {
		t.Fatal("the invalid application was loaded")
	}
	mustContain(t, "the log", e.polo.Log(), "application broken left out: application.remote (required) not defined")
}
