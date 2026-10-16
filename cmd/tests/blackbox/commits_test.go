//go:build !windows

package blackbox

import (
	"net/http"
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

// P1: Polo keeps only the commits of the refs, and finds the others when asked for:
// a commit no branch points to anymore still gets a session, by its ID or a prefix of it
func TestSessionsOfCommitsNoRefPointsTo(t *testing.T) {
	t.Parallel()
	var old string
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		old = repo.Head("main")
		repo.Commit("main", "newer", map[string]string{"newer.txt": "newer\n"})
	}})
	session := e.createSession(old, "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	if r := e.polo.Get("/s/" + old + "/page"); r.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("smart URL of the commit: %d", r.StatusCode)
	}
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/", map[string]string{"checkout": "0000000000000000000000000000000000000000", "applicationName": "app"})
	if r.StatusCode == http.StatusOK {
		t.Fatalf("a commit that does not exist got a session")
	}
	fixedSince(t, "abbreviated commit IDs are new in v2")
	if again := e.createSession(old[:10], "app"); again["uuid"] != uuid {
		t.Fatalf("an abbreviated ID got another session: %v", again["uuid"])
	}
}
