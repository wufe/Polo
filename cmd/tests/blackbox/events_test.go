//go:build !windows

package blackbox

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// The manager's event stream (new in v2): Server-Sent Events, one JSON object per message
func TestEventsAreStreamed(t *testing.T) {
	t.Parallel()
	fixedSince(t, "F01: the event stream is new in v2")
	e := startEnv(t, envOptions{})

	resp, err := http.Get(e.polo.URL + "/_polo_/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("events = %d (%s)", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	received := make(chan map[string]interface{}, 100)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var event map[string]interface{}
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) == nil {
				received <- event
			}
		}
		close(received)
	}()

	session := e.createSession("main", "app")
	seen := map[string]bool{}
	deadline := time.After(30 * time.Second)
	for !seen["session_started"] {
		select {
		case event, open := <-received:
			if !open {
				t.Fatal("the stream ended")
			}
			seen[event["type"].(string)] = true
			if event["kind"] == "session" {
				if event["session"] != session["uuid"] || event["application"] != "app" || event["checkout"] != "main" {
					t.Fatalf("session event = %v", event)
				}
				encoded, _ := json.Marshal(event)
				shape, _ := polotest.Shape(encoded)
				polotest.AssertShape(t, "event-session", shape)
			}
		case <-deadline:
			t.Fatalf("events seen: %v", seen)
		}
	}
	for _, want := range []string{"session_build", "build_started", "commands_execution_started", "healthcheck_started", "session_available"} {
		if !seen[want] {
			t.Errorf("no %s event among %v", want, seen)
		}
	}
}
