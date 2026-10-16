//go:build !windows

package blackbox

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wufe/polo/internal/polotest"
)

func TestTerminalOutputIsStreamed(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{globalExtra: []string{"features_preview:", "  advanced_terminal_output: true"}})
	if page := e.polo.Get("/_polo_/"); len(page.Body) > 0 {
		mustContain(t, "the manager page", string(page.Body), `"advancedTerminalOutput":true`)
	}
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")

	url := "ws" + strings.TrimPrefix(e.polo.URL, "http") + "/_polo_/api/session/" + uuid + "/logs"
	connection, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	defer connection.Close()
	connection.SetReadDeadline(time.Now().Add(10 * time.Second))
	var received strings.Builder
	for !strings.Contains(received.String(), "build: done") {
		messageType, data, err := connection.ReadMessage()
		if err != nil {
			t.Fatalf("reading the terminal stream: %v\nreceived so far:\n%s", err, received.String())
		}
		if messageType != websocket.BinaryMessage {
			continue
		}
		received.Write(data)
	}
	mustContain(t, "the terminal output", received.String(), "./build.sh", "build: installing dependencies")

	if _, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.polo.URL, "http")+"/_polo_/api/session/00000000-0000-0000-0000-000000000000/logs", nil); err == nil {
		t.Fatal("terminal stream of an unknown session accepted")
	}

	fixedSince(t, "S2: the terminal stream accepted connections from any origin")
	header := http.Header{"Origin": []string{"https://evil.example.com"}}
	if _, response, err := websocket.DefaultDialer.Dial(url, header); err == nil || response == nil || response.StatusCode != 403 {
		t.Fatalf("cross-origin terminal stream: %v", err)
	}
}

func TestTiltDashboardsAreProxiedByTheIntegrationsServer(t *testing.T) {
	t.Parallel()
	integrationsPort := polotest.FreePort(t)
	e := startEnv(t, envOptions{
		globalExtra: []string{
			"integrations:",
			"  enabled: true",
			"  server:",
			"    host: 127.0.0.1",
			fmt.Sprintf("    port: %d", integrationsPort),
			"  tilt:",
			"    enabled: true",
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				ExtraCommands: []string{`echo "Tilt started on http://127.0.0.1:{{port}}/"`}}}
		},
	})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")

	r := e.polo.Get("/_polo_/api/session/" + uuid + "/status/integrations")
	e.assertShape("session-integrations-tilt", r)
	dashboards := asArray(t, asObject(t, asObject(t, result(t, r))["tilt"])["dashboards"])
	if len(dashboards) != 1 {
		t.Fatalf("dashboards = %v", dashboards)
	}
	dashboard := asObject(t, dashboards[0])
	port := asObject(t, e.sessionByCheckout("main"))["port"].(float64)
	if dashboard["url"] != fmt.Sprintf("http://127.0.0.1:%d/", int(port)) {
		t.Fatalf("dashboard = %v", dashboard)
	}

	integrations := fmt.Sprintf("http://127.0.0.1:%d", integrationsPort)
	client := e.polo.Client()
	resp, err := client.Get(integrations + "/tilt/" + uuid + "/" + dashboard["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 307 || resp.Header.Get("Location") != "/" {
		t.Fatalf("tilt link = %d, Location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == "PoloIntegrationSession" {
			cookie = c.Value
		}
	}
	if cookie != "tilt|"+uuid+"|"+dashboard["id"].(string) {
		t.Fatalf("integration cookie = %q", cookie)
	}
	req, _ := http.NewRequest(http.MethodGet, integrations+"/echo", nil)
	req.AddCookie(&http.Cookie{Name: "PoloIntegrationSession", Value: cookie})
	proxied, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer proxied.Body.Close()
	if proxied.StatusCode != 200 || proxied.Header.Get("X-Powered-By") != "testapp" {
		t.Fatalf("dashboard proxied = %d", proxied.StatusCode)
	}
	resp, err = http.Get(integrations + "/anything")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("integrations server without a cookie = %d", resp.StatusCode)
	}
}
