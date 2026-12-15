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

var testappPID = regexp.MustCompile(`listening on 127\.0\.0\.1:\d+ \(pid (\d+)`)

// A server that dies by itself (a Go program crashing: SIGABRT dumps its goroutines, exit status
// 2): Polo says how in the session's log, keeps its last lines (logs.exit_lines) and serves them;
// after a restart of Polo too, which is not its parent any more then (its shell writes the code)
func TestTheLastLinesOfAServerThatDiesAreKept(t *testing.T) {
	t.Parallel()
	fixedSince(t, "a server that died left only 'Background command exited', its output deleted")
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
      retries: 3
    logs:
      exit_lines: 40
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

	// The pid of the server running, once it is not the one given
	serverPID := func(not int) int {
		pid := 0
		polotest.Eventually(t, 60*time.Second, "a running server", func() bool {
			s := e.sessionByCheckout("main")
			if s == nil || s["status"] != "started" {
				return false
			}
			for _, message := range e.sessionLogs(s["uuid"].(string)) {
				if match := testappPID.FindStringSubmatch(message); match != nil {
					pid, _ = strconv.Atoi(match[1])
				}
			}
			return pid != 0 && pid != not && syscall.Kill(pid, 0) == nil
		})
		return pid
	}
	// The ends kept of the application, newest first, once there are count of them
	exits := func(count int) []interface{} {
		var list []interface{}
		polotest.Eventually(t, 30*time.Second, fmt.Sprintf("%d ends kept", count), func() bool {
			r := e.polo.Get("/_polo_/api/application/app/exits")
			if r.StatusCode != http.StatusOK {
				t.Fatalf("exits: %d %s", r.StatusCode, r.Body)
			}
			list = asArray(t, result(t, r))
			return len(list) >= count
		})
		return list
	}
	check := func(summary map[string]interface{}) {
		t.Helper()
		if summary["status"] != "exit status 2" || summary["reason"] != "exited" || summary["session"] != uuid || summary["checkout"] != "main" {
			t.Fatalf("kept %v", summary)
		}
		if _, ok := summary["lines"]; ok || summary["lineCount"].(float64) < 1 {
			t.Fatalf("the list gives the lines: %v", summary)
		}
		r := e.polo.Get("/_polo_/api/exits/" + summary["id"].(string))
		if r.StatusCode != http.StatusOK {
			t.Fatalf("exit: %d %s", r.StatusCode, r.Body)
		}
		lines := asArray(t, asObject(t, result(t, r))["lines"])
		text := fmt.Sprint(lines...)
		// Go prints why first (SIGABRT: abort), then every goroutine and the registers, more than
		// 40 lines: the beginning of the crash is kept with its end
		if len(lines) > 40 || !strings.Contains(text, "SIGABRT: abort") || !strings.Contains(text, "goroutine") || !strings.Contains(text, "lines left out") {
			t.Fatalf("kept %d lines: %v", len(lines), lines)
		}
	}

	// It crashes while Polo is its parent
	pid := serverPID(0)
	syscall.Kill(pid, syscall.SIGABRT)
	check(asObject(t, exits(1)[0]))
	if !e.logsContain(uuid, "exited by itself: exit status 2") {
		t.Fatalf("the session log does not say how it ended: %v", e.sessionLogs(uuid))
	}

	// Polo restarts, the server started again crashes: its shell said how
	pid = serverPID(pid)
	polo.Restart()
	e.waitForApp("app")
	e.waitForStatus(uuid, "started")
	syscall.Kill(pid, syscall.SIGABRT)
	check(asObject(t, exits(2)[0]))

	if r := e.polo.Get("/_polo_/api/exits/none"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown end: %d", r.StatusCode)
	}
}

func TestWhatRanWhenTheHealthcheckGaveUpIsKept(t *testing.T) {
	t.Parallel()
	fixedSince(t, "a server that never answered was stopped without a word on what it was doing")
	repo := polotest.NewRepository(t, map[string]string{"README.md": "never answers"})
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    target: http://127.0.0.1:{{port}}
    healthcheck:
      url: /health
      retry_interval: 0.5
      max_retries: 3
    startup:
      timeout: 60
    commands:
      start:
        - command: sleep 297
          fire_and_forget: true
`, repo.Path)
	})
	e := &env{t: t, polo: polo, repo: repo}
	e.waitForApp("app")
	uuid := e.createSession("main", "app")["uuid"].(string)

	var exit map[string]interface{}
	polotest.Eventually(t, 60*time.Second, "the end kept", func() bool {
		r := e.polo.Get("/_polo_/api/application/app/exits")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("exits: %d %s", r.StatusCode, r.Body)
		}
		list := asArray(t, result(t, r))
		if len(list) == 0 {
			return false
		}
		exit = asObject(t, list[0])
		return true
	})
	if exit["reason"] != "healthcheck_failed" || exit["session"] != uuid || exit["lineCount"].(float64) != 0 {
		t.Fatalf("kept %v", exit)
	}
	// The command itself, not the shell Polo runs it in
	processes := fmt.Sprint(asArray(t, exit["processes"])...)
	if !strings.Contains(processes, ": sleep 297") || strings.Contains(processes, "status=$?") {
		t.Fatalf("what ran: %v", exit["processes"])
	}
}
