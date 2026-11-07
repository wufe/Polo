//go:build !windows

package blackbox

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// repositoryFile is a polo.yaml that starts the test application with a label of its own: the
// sessions that take it answer "plain from-repository"
func repositoryFile(testapp string) string {
	return fmt.Sprintf(`commands:
  start:
    - command: %s -detach -log testapp.log -port {{port}} -label from-repository -ppid $PPID
  stop:
    - command: kill {{testapp_pid}}
      continue_on_error: true
healthcheck:
  url: /health
roles:
  anonymous: [use]
`, testapp)
}

// plainOf is what the session answers on /plain.txt, straight from its port
func plainOf(t *testing.T, session object) string {
	t.Helper()
	r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%v/plain.txt", session["port"]))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	return string(body)
}

// The polo.yaml of an application's folder (the first of its paths, else the root) comes before
// the application's options; repository_configuration: false leaves it out, a polo.yaml that is a
// configuration of Polo itself is left out, and one Polo cannot take fails the session
func TestTheRepositoryPoloYamlComesFirst(t *testing.T) {
	fixedSince(t, "the repository's polo.yaml is new in v2")
	t.Parallel()
	_, testapp := polotest.Binaries(t)
	files := map[string]string{
		"apps/web/index.txt": "web\n",
		"apps/web/polo.yaml": repositoryFile(testapp),
		// At the root: a configuration of Polo itself, which says nothing of the application
		"polo.yaml": "applications: []\n",
	}
	e := startEnv(t, envOptions{files: files, prepare: func(repo *polotest.Repository) {
		servedOverFile(repo)
		repo.Commit("broken", "A polo.yaml without start commands", map[string]string{"apps/web/polo.yaml": "commands:\n  stop:\n    - command: 'true'\n"})
	}, apps: fileRemote(
		polotest.App{Name: "app", IsDefault: true, Extra: "paths:\n  - apps/web\n"},
		polotest.App{Name: "off", Extra: "paths:\n  - apps/web\nrepository_configuration: false\n"},
		polotest.App{Name: "root"},
	)})

	app := e.builtSessionOf("main", "app")
	if plain := plainOf(t, app); plain != "plain from-repository" {
		t.Errorf("app answers %q: its polo.yaml was not taken", plain)
	}
	logs := strings.Join(e.sessionLogs(app["uuid"].(string)), "\n")
	mustContain(t, "the logs of app", logs,
		"Taking apps/web/polo.yaml of the repository: what it says comes before the application's options",
		"apps/web/polo.yaml of the repository: roles is not taken from the repository")

	off := e.builtSessionOf("main", "off")
	if plain := plainOf(t, off); plain == "plain from-repository" {
		t.Errorf("off answers %q: repository_configuration: false did not leave the file out", plain)
	}
	root := e.builtSessionOf("main", "root")
	if plain := plainOf(t, root); plain == "plain from-repository" {
		t.Errorf("root answers %q", plain)
	}
	mustContain(t, "the logs of root", strings.Join(e.sessionLogs(root["uuid"].(string)), "\n"),
		"polo.yaml of the repository: it is a configuration of Polo itself")

	// A file Polo cannot take fails the session: the application's commands never run instead
	uuid := e.createSession("broken", "app")["uuid"].(string)
	polotest.Eventually(t, 60*time.Second, "the broken polo.yaml to fail its session", func() bool {
		status := e.sessionStatus(uuid)
		return status != nil && status["status"] == "start_failed"
	})
	r := e.polo.Get("/_polo_/api/failed/" + uuid + "/logs")
	encoded, _ := json.Marshal(result(t, r))
	mustContain(t, "the failure logs", string(encoded), "apps/web/polo.yaml of the repository cannot be taken: commands.start (required with commands) not defined")
}

// builtSessionOf is builtSession of another application
func (e *env) builtSessionOf(checkout string, application string) object {
	e.t.Helper()
	uuid := e.createSession(checkout, application)["uuid"].(string)
	e.waitForStatus(uuid, "started")
	for _, s := range e.aliveSessions() {
		if s["uuid"] == uuid {
			return s
		}
	}
	e.t.Fatalf("session %s is not alive", uuid)
	return nil
}
