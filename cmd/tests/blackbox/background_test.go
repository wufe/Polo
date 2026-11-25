//go:build !windows

package blackbox

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// sessionLogs returns the messages of the logs of an alive session (read with headers)
func (e *env) sessionLogs(uuid string, headers ...string) []string {
	e.t.Helper()
	r := e.polo.Get("/_polo_/api/session/"+uuid+"/logs/<none>", headers...)
	if r.StatusCode != http.StatusOK {
		e.t.Fatalf("logs of %s: %d %s", uuid, r.StatusCode, r.Body)
	}
	messages := []string{}
	for _, log := range asArray(e.t, asObject(e.t, result(e.t, r))["logs"]) {
		messages = append(messages, asObject(e.t, log)["message"].(string))
	}
	return messages
}

func (e *env) logsContain(uuid string, text string) bool {
	for _, message := range e.sessionLogs(uuid) {
		if strings.Contains(message, text) {
			return true
		}
	}
	return false
}

var backgroundPID = regexp.MustCompile(`Running in the background \(pid (\d+)\)`)

// K5: a fire_and_forget command keeps running (a server in the foreground, here):
// its output reaches the logs, it survives a restart of Polo and stops with the session
func TestFireAndForgetCommandsRunInTheBackground(t *testing.T) {
	t.Parallel()
	fixedSince(t, "K5: fire_and_forget is parsed but ignored by v1")
	_, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{"build.sh": polotest.BuildScript})
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    target: http://127.0.0.1:{{port}}
    healthcheck:
      url: /health
      retry_interval: 0.5
      max_retries: 20
    startup:
      timeout: 60
    commands:
      start:
        - command: ./build.sh
        - command: %s -port {{port}} -label {{name}} -ppid %d
          fire_and_forget: true
`, repo.Path, testapp, os.Getpid())
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	e.waitForApp("app")
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")

	// The output of the server goes to the session logs
	polotest.Eventually(t, 10*time.Second, "the server output in the logs", func() bool {
		return e.logsContain(uuid, "listening on 127.0.0.1")
	})
	pid := 0
	for _, message := range e.sessionLogs(uuid) {
		if match := backgroundPID.FindStringSubmatch(message); match != nil {
			pid, _ = strconv.Atoi(match[1])
		}
	}
	if pid == 0 || syscall.Kill(pid, 0) != nil {
		t.Fatalf("no background process running (pid %d)", pid)
	}

	// Polo restarts, the server does not
	polo.Restart()
	e.waitForApp("app")
	e.waitForStatus(uuid, "started")
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("the background process %d died with Polo", pid)
	}

	// Deleting the session stops it, although no stop command does
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 15*time.Second, "the background process to stop", func() bool {
		return syscall.Kill(pid, 0) != nil
	})
}

// The fire_and_forget commands stop in the reverse order of their start, each once the one
// started after it is gone: a server goes before the database it started after (it drains with
// it; a database that waits for its clients, as Postgres's smart shutdown does, then stops at once)
func TestBackgroundCommandsStopInTheReverseOrder(t *testing.T) {
	t.Parallel()
	fixedSince(t, "K5: fire_and_forget is parsed but ignored by v1")
	_, testapp := polotest.Binaries(t)
	// service.sh <name> <file>: runs until SIGTERM, then writes its name into the file
	repo := polotest.NewRepository(t, map[string]string{
		"build.sh":   polotest.BuildScript,
		"service.sh": "trap 'echo \"$1\" >> \"$2\"; exit 0' TERM\nwhile :; do sleep 0.1; done\n",
	})
	stopped := filepath.Join(t.TempDir(), "stopped")
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    target: http://127.0.0.1:{{port}}
    healthcheck:
      url: /health
      retry_interval: 0.5
      max_retries: 20
    startup:
      timeout: 60
    commands:
      start:
        - command: ./build.sh
        - command: sh service.sh database %s
          fire_and_forget: true
        - command: %s -port {{port}} -label {{name}} -ppid %d
          fire_and_forget: true
        - command: sh service.sh application %s
          fire_and_forget: true
`, repo.Path, stopped, testapp, os.Getpid(), stopped)
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	e.waitForApp("app")
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")

	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: %d %s", r.StatusCode, r.Body)
	}
	var order []byte
	polotest.Eventually(t, 20*time.Second, "both services to stop", func() bool {
		order, _ = os.ReadFile(stopped)
		return strings.Count(string(order), "\n") >= 2
	})
	if got := strings.Fields(string(order)); strings.Join(got, ",") != "application,database" {
		t.Fatalf("stopped in the order %v, want the application first, then the database", got)
	}
}

// A session whose server is gone (it crashed, or died while Polo was stopped) starts again at
// once: Polo used to wait for every healthcheck attempt to fail, then left it stopped until a
// new commit
func TestASessionWhoseServerIsGoneStartsAgain(t *testing.T) {
	t.Parallel()
	fixedSince(t, "a dead server waited for max_retries, then stayed down")
	_, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{"build.sh": polotest.BuildScript})
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    target: http://127.0.0.1:{{port}}
    healthcheck:
      url: /health
      retry_interval: 1
      max_retries: 100
    startup:
      timeout: 60
      retries: 2
    commands:
      start:
        - command: ./build.sh
        - command: %s -port {{port}} -label {{name}} -ppid %d
          fire_and_forget: true
`, repo.Path, testapp, os.Getpid())
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	e.waitForApp("app")
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")

	// The pid of the server, once it is not the one given
	serverPID := func(not int) int {
		pid := 0
		polotest.Eventually(t, 30*time.Second, "a running server", func() bool {
			s := e.sessionByCheckout("main")
			if s == nil || s["status"] != "started" {
				return false
			}
			pid = 0
			for _, message := range e.sessionLogs(s["uuid"].(string)) {
				if match := backgroundPID.FindStringSubmatch(message); match != nil {
					pid, _ = strconv.Atoi(match[1])
				}
			}
			return pid != 0 && pid != not && syscall.Kill(pid, 0) == nil
		})
		return pid
	}

	// It crashes: started again in seconds (100 attempts would take 100)
	pid := serverPID(0)
	syscall.Kill(-pid, syscall.SIGKILL)
	started := time.Now()
	pid = serverPID(pid)
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatalf("started again after %s", elapsed)
	}

	// It dies while Polo is stopped: the next Polo starts it again in seconds
	polo.Stop()
	syscall.Kill(-pid, syscall.SIGKILL)
	polo.Restart()
	e.waitForApp("app")
	started = time.Now()
	serverPID(pid)
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatalf("started again after a restart in %s", elapsed)
	}
	if alive := e.aliveSessions(); len(alive) != 1 {
		t.Fatalf("alive sessions = %v", alive)
	}
}
