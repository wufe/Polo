package blackbox

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// helper.activity: the helper of a session says what the session replacing it does. The status
// of its session carries it (activity): the new commit of its watched branch builds (the start
// command it runs, for who may watch it), then serves; the page carries the mode
func TestTheStatusSaysWhatTheReplacementDoes(t *testing.T) {
	t.Parallel()
	fixedSince(t, "helper.activity is new in v2")
	e := startEnv(t, envOptions{
		prepare: func(repo *polotest.Repository) {
			repo.Commit("dev", "Dev branch", map[string]string{"dev.txt": "1"})
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
				ExtraCommands:       []string{"sleep 4"},
				StartHealthchecking: true,
				Extra:               "recycle:\n  replace: stop_first\nhelper:\n  activity: expand\nfetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true"}}
		},
	})
	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	old := first["uuid"].(string)
	if s := e.sessionStatus(old); s["activity"] != nil {
		t.Fatalf("an activity with nothing replacing the session: %v", s)
	}
	if page := e.polo.Get("/_polo_/"); len(page.Body) > 0 {
		client := e.polo.Client()
		e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+old+"/track", nil)
		mustContain(t, "the page", string(e.polo.Do(client, http.MethodGet, "/page", nil).Body), `data-activity="expand"`)
	}

	commit := e.repo.Commit("dev", "Dev, second commit", map[string]string{"dev.txt": "2"})
	activity := func() map[string]interface{} {
		a, _ := e.sessionStatus(old)["activity"].(map[string]interface{})
		return a
	}
	var building map[string]interface{}
	polotest.Eventually(t, 60*time.Second, "the old session to say that its replacement runs sleep", func() bool {
		building = activity()
		return building != nil && building["kind"] == "building" && building["command"] == "sleep"
	})
	if building["commitID"] != commit || building["session"] == "" || !strings.HasPrefix(building["commitMessage"].(string), "Dev, second commit") {
		t.Fatalf("building: %v", building)
	}
	if step, steps := building["step"].(float64), building["steps"].(float64); step < 2 || step >= steps {
		t.Fatalf("building at step %v of %v", step, steps)
	}
	polotest.Eventually(t, 60*time.Second, "the old session to say that its replacement serves", func() bool {
		a := activity()
		return a != nil && a["kind"] == "live" && a["commitID"] == commit
	})
}

// Regression: a page the application compresses with Brotli when the browser takes it
// (dev.verve.bminds.io) passed through without the helper, Polo decoding gzip only: it asks for
// gzip now, or for nothing
func TestTheHelperGetsIntoPagesTheApplicationWouldSendInBrotli(t *testing.T) {
	t.Parallel()
	fixedSince(t, "pages the application sent in Brotli passed through without the helper")
	e := startEnv(t, envOptions{})
	if page := e.polo.Get("/_polo_/"); len(page.Body) == 0 {
		t.Skip("the client is not built into this binary")
	}
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	get := func(accept string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.polo.URL+"/negotiated.html", nil)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("Accept-Encoding", accept)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var reader io.Reader = resp.Body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(resp.Body)
			if err != nil {
				t.Fatalf("not gzip: %v", err)
			}
			reader = gz
		}
		body, _ := io.ReadAll(reader)
		return resp, string(body)
	}
	resp, body := get("gzip, deflate, br, zstd")
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", resp.Header.Get("Content-Encoding"))
	}
	mustContain(t, "the page of a browser taking gzip and br", body, `id="polo-session-helper"`, "<h1>")
	resp, body = get("br")
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("Content-Encoding without gzip = %q", resp.Header.Get("Content-Encoding"))
	}
	mustContain(t, "the page of a browser taking br only", body, `id="polo-session-helper"`, "<h1>")
}
