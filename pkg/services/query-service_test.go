package services

import (
	"sync"
	"testing"

	"github.com/dgraph-io/badger/v3"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

// Regression: matching iterated over a map, so "feature" or "feature/x" won at random (K8)
func TestLongestCheckoutMatch(t *testing.T) {
	checkouts := []string{"feature", "feature/x", "origin/feature/x", "main", "v1.0"}
	cases := []struct {
		input     string
		trimSlash bool
		checkout  string
		rest      string
		found     bool
	}{
		{"feature/x/page", true, "feature/x", "page", true},
		{"feature/x", true, "feature/x", "", true},
		{"feature/y", true, "feature", "y", true},
		{"feature", true, "feature", "", true},
		{"main/a/b?c=d", true, "main", "a/b?c=d", true},
		{"origin/feature/x/z", true, "origin/feature/x", "z", true},
		// The checkout must end at a "/": "feature-2" is not "feature"
		{"feature-2/page", false, "", "", false},
		{"feature/x/page", false, "feature/x", "/page", true},
		{"unknown", true, "", "", false},
		{"", true, "", "", false},
	}
	for _, c := range cases {
		for i := 0; i < 20; i++ { // order of the candidates must not matter
			shuffled := append([]string(nil), checkouts...)
			for j := range shuffled {
				k := (j*7 + i) % len(shuffled)
				shuffled[j], shuffled[k] = shuffled[k], shuffled[j]
			}
			checkout, rest, found := longestCheckoutMatch(c.input, shuffled, c.trimSlash)
			if checkout != c.checkout || rest != c.rest || found != c.found {
				t.Fatalf("longestCheckoutMatch(%q) = %q, %q, %v; want %q, %q, %v", c.input, checkout, rest, found, c.checkout, c.rest, c.found)
			}
		}
	}
}

type testEnvironment struct{}

func (e *testEnvironment) IsTest() bool                { return true }
func (e *testEnvironment) IsDev() bool                 { return false }
func (e *testEnvironment) IsDebugRace() bool           { return false }
func (e *testEnvironment) IsDiagnostics() bool         { return false }
func (e *testEnvironment) DevServerURL() string        { return "" }
func (e *testEnvironment) GetExecutableFolder() string { return "" }

// newQueryService returns a query service over one default application, "app",
// with a main branch (marked main), feature/x and a tag v1
func newQueryService(t *testing.T) (*QueryService, *models.Application) {
	t.Helper()
	mutexBuilder := func() utils.RWLocker { return &sync.RWMutex{} }
	logger := logging.Discard()
	conf := models.BuildApplicationConfiguration("app").
		WithRemote("https://example.com/repo.git").
		WithStartCommand("true").
		WithStopCommand("true").
		SetAsDefault(true).
		WithBranch(models.BuildBranchConfigurationMatch("^main$").SetMain(true))
	application, err := models.NewApplicationBuilder(mutexBuilder, logger).Build(conf, "app.yml")
	if err != nil {
		t.Fatal(err)
	}
	application.WithLock(func(a *models.Application) {
		for name, hash := range map[string]string{"main": "aaa", "feature/x": "bbb", "v1": "ccc", "aaa": "aaa", "bbb": "bbb", "ccc": "ccc"} {
			a.ObjectsToHashMap[name] = hash
		}
		a.BranchesMap["main"] = &models.Branch{}
		a.BranchesMap["feature/x"] = &models.Branch{}
		for _, hash := range []string{"aaa", "bbb", "ccc"} {
			a.CommitMap[hash] = &object.Commit{}
		}
	})
	appStorage := storage.NewApplication(&testEnvironment{})
	appStorage.Add(application)
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	sessionStorage := storage.NewSession(&memoryDatabase{db}, mutexBuilder, logger)
	return NewQueryService(&testEnvironment{}, sessionStorage, appStorage, logger), application
}

type memoryDatabase struct{ db *badger.DB }

func (d *memoryDatabase) GetDB() *badger.DB { return d.db }

func TestSmartURLResolution(t *testing.T) {
	query, _ := newQueryService(t)
	cases := []struct{ input, checkout, path string }{
		{"feature/x", "feature/x", ""},
		{"feature/x/a/b", "feature/x", "a/b"},
		{"v1/page", "v1", "page"},
		{"bbb/page", "bbb", "page"},
	}
	for _, c := range cases {
		checkout, application, path, found, session := query.GetMatchingCheckoutBySmartUrl(c.input)
		if !found || checkout != c.checkout || path != c.path || application != "app" || session != nil {
			t.Errorf("/s/%s = %q %q %q %v %v", c.input, checkout, application, path, found, session)
		}
	}
	if _, _, _, found, _ := query.GetMatchingCheckoutBySmartUrl("unknown/page"); found {
		t.Error("an unknown checkout was found")
	}
}

func TestPermalinkResolution(t *testing.T) {
	query, application := newQueryService(t)
	hash := application.GetConfiguration().Hash
	checkout, app, path, found := query.GetMatchingCheckoutByPermalink(hash + "/bbb/some/path")
	if !found || checkout != "bbb" || app != "app" || path != "some/path" {
		t.Fatalf("permalink = %q %q %q %v", checkout, app, path, found)
	}
	if _, _, _, found := query.GetMatchingCheckoutByPermalink(hash + "/zzz/path"); found {
		t.Fatal("a permalink to an unknown commit was found")
	}
	if _, _, _, found := query.GetMatchingCheckoutByPermalink("nohash"); found {
		t.Fatal("a permalink without an app hash was found")
	}
}

func TestForwardLinkResolution(t *testing.T) {
	query, application := newQueryService(t)
	hash := application.GetConfiguration().Hash
	cases := []struct{ input, checkout, path string }{
		{"feature/x/echo", "feature/x", "/echo"},
		{hash + "/feature/x/echo", "feature/x", "/echo"},
		{"ccc", "ccc", ""},
		// Nothing matches: the main branch, with the whole path
		{"about/us", "main", "about/us"},
		{"", "main", ""},
	}
	for _, c := range cases {
		checkout, app, path, found := query.GetMatchingCheckoutByForwardLink(c.input)
		if !found || checkout != c.checkout || path != c.path || app != "app" {
			t.Errorf("/f/%s = %q %q %q %v", c.input, checkout, app, path, found)
		}
	}
}
