//go:build !windows

package blackbox

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	// The failure is stored once the session stopped
	var encoded []byte
	polotest.Eventually(t, 20*time.Second, "the failure logs", func() bool {
		encoded, _ = json.Marshal(result(t, e.polo.Get("/_polo_/api/failed/"+uuid+"/logs")))
		return string(encoded) != "null"
	})
	mustContain(t, "the failure logs", string(encoded), "apps/web/polo.yaml of the repository cannot be taken: commands.start (required with commands) not defined")
}

// The polo.yaml Polo takes is the one of the first path as written (apps/web here), not of the
// first in alphabetical order (apps/lib): for the sessions, and for Detect
func TestTheRepositoryPoloYamlIsOfTheFirstPathAsWritten(t *testing.T) {
	fixedSince(t, "the repository's polo.yaml is new in v2")
	t.Parallel()
	_, testapp := polotest.Binaries(t)
	files := map[string]string{
		"apps/web/index.txt": "web\n",
		"apps/web/polo.yaml": repositoryFile(testapp),
		"apps/lib/lib.txt":   "lib\n",
		// Taken, it would fail the session: commands without start
		"apps/lib/polo.yaml": "commands:\n  stop:\n    - command: 'true'\n",
	}
	e := startEnv(t, envOptions{files: files, prepare: servedOverFile, apps: fileRemote(
		polotest.App{Name: "app", IsDefault: true, Extra: "paths:\n  - apps/web\n  - apps/lib\n"},
	)})

	app := e.builtSessionOf("main", "app")
	if plain := plainOf(t, app); plain != "plain from-repository" {
		t.Errorf("app answers %q: apps/web/polo.yaml was not taken", plain)
	}
	mustContain(t, "the logs of app", strings.Join(e.sessionLogs(app["uuid"].(string)), "\n"),
		"Taking apps/web/polo.yaml of the repository")

	admin := becomeAdmin(t, e)
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/configuration/detect",
		map[string]interface{}{"remote": e.repo.Path, "paths": []string{"apps/web", "apps/lib"}, "branch": "main"}, "Cookie", admin)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("detect = %d %s", r.StatusCode, r.Body)
	}
	if found := asObject(t, result(t, r)); found["folder"] != "apps/web" || asObject(t, found["repositoryFile"])["path"] != "apps/web/polo.yaml" {
		t.Fatalf("detect = folder %v, repositoryFile %v; want apps/web", found["folder"], found["repositoryFile"])
	}
}

// The clean commands of the repository's polo.yaml run when its session is cleaned up: from the
// folder of the file, before Polo deletes the session's folder (a build tool's state outside the
// folder, as Bazel's output base, is freed there)
func TestTheRepositoryPoloYamlCleansItsSession(t *testing.T) {
	fixedSince(t, "the repository's polo.yaml is new in v2")
	t.Parallel()
	_, testapp := polotest.Binaries(t)
	marker := filepath.Join(t.TempDir(), "cleaned")
	file := fmt.Sprintf(`commands:
  start:
    - command: %s -detach -log testapp.log -port {{port}} -label from-repository -ppid $PPID
  stop:
    - command: kill {{testapp_pid}}
      continue_on_error: true
  clean:
    - command: sh -c 'pwd > %s'
healthcheck:
  url: /health
`, testapp, marker)
	e := startEnv(t, envOptions{files: map[string]string{
		"apps/web/index.txt": "web\n",
		"apps/web/polo.yaml": file,
	}, prepare: servedOverFile, apps: fileRemote(
		polotest.App{Name: "app", IsDefault: true, Extra: "paths:\n  - apps/web\n"},
	)})

	session := e.builtSessionOf("main", "app")
	uuid := session["uuid"].(string)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the clean commands ran while the session runs")
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: %d %s", r.StatusCode, r.Body)
	}
	var folder []byte
	polotest.Eventually(t, 30*time.Second, "the repository's clean commands to run", func() bool {
		folder, _ = os.ReadFile(marker)
		return len(folder) > 0
	})
	// pwd ran there: the folder of the file existed when they ran
	if got := strings.TrimSpace(string(folder)); !strings.HasSuffix(got, "/apps/web") {
		t.Fatalf("the clean commands ran in %q, want the folder of apps/web/polo.yaml", got)
	}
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

// Detect reads a branch of a remote for the application editor: the folder of its paths, the
// polo.yaml that would come first, and the presets its files suggest
func TestDetectReadsTheApplicationsFolder(t *testing.T) {
	fixedSince(t, "Detect is new in v2")
	t.Parallel()
	files := map[string]string{
		"apps/web/package.json": `{"scripts": {"build": "vite build"}, "devDependencies": {"vite": "8.3.5"}}`,
		"apps/web/polo.yaml":    "commands:\n  start:\n    - command: make serve\n      fire_and_forget: true\nremote: elsewhere\n",
		"pnpm-lock.yaml":        "lockfileVersion: '9.0'\n",
	}
	e := startEnv(t, envOptions{files: files, prepare: func(repo *polotest.Repository) {
		repo.Git("checkout", "-q", "-b", "feature/plain")
		repo.Git("rm", "-q", "apps/web/polo.yaml")
		repo.Git("commit", "-q", "-m", "Without it")
		repo.Git("checkout", "-q", "main")
	}})
	admin := becomeAdmin(t, e)
	detect := func(body map[string]interface{}) object {
		t.Helper()
		r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/configuration/detect", body, "Cookie", admin)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("detect = %d %s", r.StatusCode, r.Body)
		}
		return asObject(t, result(t, r))
	}
	found := detect(map[string]interface{}{"application": "app", "remote": e.repo.Path, "paths": []string{"apps/web"}, "main": "^main$"})
	if found["branch"] != "main" || found["folder"] != "apps/web" || found["found"] != true || len(asArray(t, found["branches"])) != 2 {
		t.Fatalf("detect = %v", found)
	}
	file := asObject(t, found["repositoryFile"])
	if file["path"] != "apps/web/polo.yaml" || !strings.Contains(fmt.Sprint(file["warnings"]), "remote is not taken from the repository") {
		t.Errorf("repositoryFile = %v", file)
	}
	presets := asArray(t, found["presets"])
	if len(presets) < 1 || asObject(t, presets[0])["id"] != "vite" {
		t.Fatalf("presets = %v", presets)
	}
	start := asArray(t, asObject(t, asObject(t, asObject(t, presets[0])["configuration"])["commands"])["start"])
	if first := asObject(t, start[0]); first["command"] != "pnpm install --frozen-lockfile --ignore-scripts" || first["working_dir"] != "./apps/web" {
		t.Errorf("the first start command = %v", first)
	}

	plain := detect(map[string]interface{}{"remote": e.repo.Path, "paths": []string{"apps/web"}, "branch": "feature/plain"})
	if plain["branch"] != "feature/plain" || plain["repositoryFile"] != nil {
		t.Errorf("detect of feature/plain = %v", plain)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/configuration/detect", map[string]interface{}{"remote": "/nowhere/at/all"}, "Cookie", admin); r.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("a remote that is not there = %d %s", r.StatusCode, r.Body)
	}
}
