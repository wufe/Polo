package models

import (
	"bytes"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

// Polo's log gets the events of a session at their level, the output of its commands
// at debug level without colours; the session logs keep the output as it was printed
func TestSessionLinesInPolosLog(t *testing.T) {
	for _, debug := range []bool{false, true} {
		var out bytes.Buffer
		logger := logging.New(&out, slog.LevelInfo)
		if debug {
			logging.EnableDebug(logger)
		}
		session := newSession(&Session{UUID: "3f6cd9c1-0000-4000-8000-000000000000", ApplicationName: "ibis"},
			func() utils.RWLocker { return &sync.RWMutex{} }, logger, false)

		coloured := "\x1b[90m1:47PM\x1b[0m \x1b[31mERR\x1b[0m reverse proxy failed"
		session.LogInfo([]byte("Creating session"))
		session.LogStdin([]byte("go run ./cmd/ibis"))
		session.LogStdout([]byte(coloured))
		session.LogStderr([]byte("\tat main.go:12"))
		session.LogWarn([]byte("Session health degraded"))
		session.LogError([]byte("Session healthcheck failed"))

		want := []string{
			"INFO  [ibis 3f6cd9c1] Creating session",
			"INFO  [ibis 3f6cd9c1] $ go run ./cmd/ibis",
			"DEBUG [ibis 3f6cd9c1 stdout] 1:47PM ERR reverse proxy failed",
			"DEBUG [ibis 3f6cd9c1 stderr] \tat main.go:12",
			"WARN  [ibis 3f6cd9c1] Session health degraded",
			"ERROR [ibis 3f6cd9c1] Session healthcheck failed",
		}
		if !debug {
			want = append(want[:2], want[4:]...)
		}
		timestamp := regexp.MustCompile(`(?m)^(\d{4}-\d{2}-\d{2} )?\d{2}:\d{2}:\d{2} `)
		if got := timestamp.ReplaceAllString(strings.TrimSuffix(out.String(), "\n"), ""); got != strings.Join(want, "\n") {
			t.Errorf("debug %v, got:\n%s\nwant:\n%s", debug, got, strings.Join(want, "\n"))
		}

		logs := session.GetLogs()
		if len(logs) != 6 || logs[2].Message != coloured || logs[2].Type != LogTypeStdout || logs[3].Message != "\tat main.go:12" {
			t.Fatalf("session logs = %+v", logs)
		}
	}
}
