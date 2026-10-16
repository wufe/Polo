//go:build !windows

package blackbox

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// sessionLogs returns the messages of the logs of an alive session
func (e *env) sessionLogs(uuid string) []string {
	e.t.Helper()
	r := e.polo.Get("/_polo_/api/session/" + uuid + "/logs/<none>")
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
