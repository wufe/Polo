//go:build !windows

package blackbox

import (
	"net/http"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// The manager's board: the history of the refs, the commits looked up by ID and a fetch on demand
func TestApplicationGraph(t *testing.T) {
	fixedSince(t, "the graph, the commit lookup and the fetch on demand are new in v2")
	t.Parallel()
	var fork, work1, work2 string
	e := startEnv(t, envOptions{prepare: func(repo *polotest.Repository) {
		fork = repo.Head("main")
		work1 = repo.Commit("feature/work", "first step", nil)
		work2 = repo.Commit("feature/work", "second step", nil)
		repo.Tag("v1", "main")
	}})

	graph := func() object {
		r := e.polo.Get("/_polo_/api/application/app/graph")
		if r.StatusCode != http.StatusOK {
			t.Fatalf("graph: %d %s", r.StatusCode, r.Body)
		}
		return asObject(t, result(t, r))
	}
	refs := func(g object) map[string]object {
		byName := map[string]object{}
		for _, ref := range asArray(t, g["refs"]) {
			o := asObject(t, ref)
			byName[o["name"].(string)] = o
		}
		return byName
	}

	g := graph()
	if g["main"] != "main" || g["fetchedAt"] == nil {
		t.Fatalf("graph: main %v, fetched at %v", g["main"], g["fetchedAt"])
	}
	byName := refs(g)
	main, work, tag := byName["main"], byName["feature/work"], byName["v1"]
	if main == nil || work == nil || tag == nil {
		t.Fatalf("refs: %v", byName)
	}
	if main["main"] != true || main["kind"] != "branch" || tag["kind"] != "tag" || tag["head"] != fork || tag["merged"] != true {
		t.Fatalf("main %v, tag %v", main, tag)
	}
	commits := asArray(t, work["commits"])
	if work["fork"] != fork || work["merged"] != false || len(commits) != 2 ||
		asObject(t, commits[0])["hash"] != work1 || asObject(t, commits[1])["hash"] != work2 {
		t.Fatalf("feature/work: %v", work)
	}
	e.assertShape("application-graph", e.polo.Get("/_polo_/api/application/app/graph"))
	if r := e.polo.Get("/_polo_/api/application/nope/graph"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("graph of an unknown application: %d", r.StatusCode)
	}

	// Any commit, by a prefix of its ID
	r := e.polo.Get("/_polo_/api/application/app/commit/" + work1[:9])
	if r.StatusCode != http.StatusOK || asObject(t, result(t, r))["hash"] != work1 {
		t.Fatalf("commit lookup: %d %s", r.StatusCode, r.Body)
	}
	e.assertShape("application-commit", r)
	if r := e.polo.Get("/_polo_/api/application/app/commit/0000000"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown commit: %d", r.StatusCode)
	}

	// A push shows up after a fetch asked for by the manager
	work3 := e.repo.Commit("feature/work", "third step", nil)
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/application/app/fetch", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("fetch: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 20*time.Second, "the new commit in the graph", func() bool {
		return refs(graph())["feature/work"]["head"] == work3
	})
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/application/nope/fetch", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("fetch of an unknown application: %d", r.StatusCode)
	}
}
