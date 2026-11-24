//go:build !windows

package blackbox

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wufe/polo/internal/polotest"
)

// dialSession opens the test application's WebSocket (/ws) through Polo, and answers the label of
// the session that took it (its first message) after checking that it sends a message back
func dialSession(t *testing.T, e *env, header http.Header) string {
	t.Helper()
	url := "ws" + strings.TrimPrefix(e.polo.URL, "http") + "/ws"
	connection, response, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		t.Fatalf("dial %s: %v (status %d)", url, err, status)
	}
	defer connection.Close()
	connection.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, label, err := connection.ReadMessage()
	if err != nil {
		t.Fatalf("reading the session's first message: %v", err)
	}
	for _, message := range []string{"ping", "a second message"} {
		if err := connection.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
			t.Fatalf("writing %q: %v", message, err)
		}
		if _, back, err := connection.ReadMessage(); err != nil || string(back) != message {
			t.Fatalf("message sent back = %q, %v; want %q", back, err, message)
		}
	}
	return string(label)
}

// An application's WebSocket goes through Polo to its session, both ways: the main branch's
// without a cookie, a branch's to the session its cookie tracks
func TestWebSocketsReachTheSession(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("feature/x", "Feature x", map[string]string{"x.txt": "x"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				Extra: "fetch:\n  interval: 1\nbranches:\n  - test: ^main$\n    main: true\n    watch: true"}}
		},
	})
	var main object
	polotest.Eventually(t, 60*time.Second, "the main branch to start", func() bool {
		main = e.sessionByCheckout("main")
		return main != nil && main["status"] == "started"
	})
	if label := dialSession(t, e, nil); label != main["alias"] {
		t.Fatalf("WebSocket without a cookie taken by %q, want the main session %q", label, main["alias"])
	}

	// A branch: its smart URL starts it, then tracks it with the cookie
	client := e.polo.Client()
	r := e.polo.Do(client, http.MethodGet, "/s/feature/x/", nil)
	if r.StatusCode != 307 {
		t.Fatalf("smart URL = %d", r.StatusCode)
	}
	uuid := sessionUUIDFromLocation(t, r.Header.Get("Location"))
	e.waitForStatus(uuid, "started")
	r = e.polo.Do(client, http.MethodGet, "/s/feature/x/", nil)
	cookie, ok := cookieValue(r, "PoloSession")
	if !ok || cookie != uuid {
		t.Fatalf("PoloSession cookie = %q", cookie)
	}
	branch := e.sessionByCheckout("feature/x")
	if label := dialSession(t, e, http.Header{"Cookie": []string{"PoloSession=" + cookie}}); label != branch["alias"] {
		t.Fatalf("WebSocket with the branch's cookie taken by %q, want %q", label, branch["alias"])
	}
}
