//go:build !windows

package blackbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// guidesTemplate makes an application of each folder of Docs/ but tools, named after it, on a
// host of its own; Docs/b says its own roles
func guidesTemplate(remote string) polotest.App {
	return polotest.App{Name: "guides", Remote: remote, TestappFlags: fmt.Sprintf("-ppid %d", os.Getpid()), Extra: `default_hosts:
  - ${guide}.example.test
fetch:
  interval: 1
branches:
  - test: ^main$
    main: true
    watch: true
sub_applications:
  pattern: ^Docs/(?P<guide>[^/]+)$
  exclude:
    - ^Docs/tools$
  name: guide ${guide}
  applications:
    Docs/b:
      roles:
        anonymous: []
`}
}

// A template makes an application of each folder its pattern matches: never served itself, each
// of them is an application of its own (its folder as paths, the placeholders written), loaded,
// watched, kept across a restart; a folder gone takes its application away, and a name another
// application has is left out with an error
func TestATemplateMakesAnApplicationOfEachFolder(t *testing.T) {
	fixedSince(t, "sub-applications are new in v2")
	t.Parallel()
	_, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{
		"build.sh": polotest.BuildScript, "README.md": "guides\n",
		"Docs/a/index.txt": "a\n", "Docs/b/index.txt": "b\n", "Docs/tools/tool.txt": "tool\n",
	})
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.Configuration(port, home, testapp, nil,
			polotest.App{Name: "app", Remote: repo.Path, IsDefault: true}, guidesTemplate(repo.Path))
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	e.waitForApp("app")
	e.waitForApp("guide a")
	e.waitForApp("guide b")
	if e.application("guides") != nil || e.application("guide tools") != nil {
		t.Fatal("the template, or the excluded folder, is an application")
	}
	conf := asObject(t, e.application("guide a")["configuration"])
	if conf["template"] != "guides" || conf["folder"] != "Docs/a" || fmt.Sprint(conf["paths"]) != "[Docs/a]" || fmt.Sprint(conf["defaultHosts"]) != "[a.example.test]" {
		t.Errorf("guide a = %v", conf)
	}
	// Watched: their main branches start by themselves
	var a, b object
	polotest.Eventually(t, 60*time.Second, "the sessions of the guides", func() bool {
		a, b = nil, nil
		for _, session := range e.aliveSessions() {
			if session["status"] != "started" {
				continue
			}
			switch session["applicationName"] {
			case "guide a":
				a = session
			case "guide b":
				b = session
			}
		}
		return a != nil && b != nil
	})

	// A restart loads them from the last listing, before the sessions: they resume
	polo.Restart()
	e.waitForApp("guide b")
	e.waitForStatus(b["uuid"].(string), "started")
	if strings.Contains(polo.Log(), "could not be attached to any configured application") {
		t.Fatalf("a session of a sub-application was dropped at the restart:\n%s", polo.Log())
	}

	// A folder gone: its application goes, its session stops
	repo.Git("rm", "-r", "-q", "Docs/a")
	repo.Git("commit", "-q", "-m", "No more a")
	polotest.Eventually(t, 30*time.Second, "guide a to go", func() bool { return e.application("guide a") == nil })
	polotest.Eventually(t, 30*time.Second, "the session of guide a to stop", func() bool {
		status := e.sessionStatus(a["uuid"].(string))
		return status == nil || status["status"] == "stopped"
	})
	mustContain(t, "the log", polo.Log(), "[APP:guide a] Removed: guides no longer makes it")

	// A name the file writes itself: the file's application wins, the sub-application is left out
	file := filepath.Join(polo.Home, "polo.yml")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	written := strings.Replace(string(content), "applications:\n", "applications:\n"+polotest.App{Name: "guide b", Remote: repo.Path}.YAML(testapp), 1)
	if err := os.WriteFile(file, []byte(written), 0644); err != nil {
		t.Fatal(err)
	}
	polotest.Eventually(t, 20*time.Second, "the clash in the log", func() bool {
		return strings.Contains(polo.Log(), "sub-application guide b (folder Docs/b of guides) left out: polo.yml has an application of that name")
	})
	if conf := asObject(t, e.application("guide b")["configuration"]); conf["template"] != nil {
		t.Errorf("guide b is still the sub-application: %v", conf)
	}
}

// The administration sees a template with what it made, tries a pattern on a branch, and gives a
// sub-application roles of its own, which Polo writes in the template's file
func TestAdminsSeeTemplatesTryThemAndSetTheirAccess(t *testing.T) {
	fixedSince(t, "sub-applications are new in v2")
	t.Parallel()
	_, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{
		"build.sh": polotest.BuildScript, "README.md": "guides\n",
		"Docs/a/index.txt": "a\n", "Docs/b/index.txt": "b\n", "Docs/tools/tool.txt": "tool\n", "Docs/app/index.txt": "taken\n",
	})
	polo := polotest.Start(t, func(port int, home string) string {
		template := guidesTemplate(repo.Path)
		return polotest.Configuration(port, home, testapp, nil,
			polotest.App{Name: "app", Remote: repo.Path, IsDefault: true}, polotest.App{Name: "guide app", Remote: repo.Path}, template)
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	e.waitForApp("app")
	e.waitForApp("guide b")
	admin := becomeAdmin(t, e)
	do := func(method string, path string, body interface{}) object {
		t.Helper()
		r := polo.Do(nil, method, path, body, "Cookie", admin)
		if r.StatusCode != 200 {
			t.Fatalf("%s %s = %d %s", method, path, r.StatusCode, r.Body)
		}
		return asObject(t, result(t, r))
	}

	// The overview: the template, its folders, the one left out for its name
	var guides object
	polotest.Eventually(t, 10*time.Second, "the template in the overview", func() bool {
		for _, a := range asArray(t, asObject(t, asArray(t, do("GET", "/_polo_/api/configuration", nil)["files"])[0])["applications"]) {
			if application := asObject(t, a); application["name"] == "guides" {
				guides = application
			}
		}
		return guides != nil && guides["loaded"] == true && len(asArray(t, guides["subApplications"])) == 3
	})
	if fmt.Sprint(asObject(t, guides["template"])["excluded"]) != "[Docs/tools]" || asObject(t, guides["template"])["branch"] != "main" {
		t.Errorf("template = %v", guides["template"])
	}
	states := []string{}
	for _, s := range asArray(t, guides["subApplications"]) {
		item := asObject(t, s)
		states = append(states, fmt.Sprintf("%s:%v:%v", item["name"], item["loaded"], item["error"] != nil))
	}
	if strings.Join(states, " ") != "guide a:true:false guide app:false:true guide b:true:false" {
		t.Errorf("sub-applications = %v", states)
	}
	mustContain(t, "the log", polo.Log(), "sub-application guide app (folder Docs/app of guides) left out: polo.yml has an application of that name")

	// The tester: another pattern, on the template as written, without saving it
	detail := do("GET", "/_polo_/api/configuration/applications/guides", nil)
	set := asObject(t, detail["set"])
	asObject(t, set["sub_applications"])["pattern"] = "^Docs/(?P<guide>[a-b])$"
	tried := do("POST", "/_polo_/api/configuration/sub-applications/test", map[string]interface{}{"application": "guides", "template": set})
	candidates := asArray(t, tried["candidates"])
	if tried["branch"] != "main" || len(candidates) != 2 || asObject(t, candidates[0])["state"] != "loaded" || fmt.Sprint(asObject(t, candidates[0])["hosts"]) != "[a.example.test]" {
		t.Errorf("tried = %v", tried)
	}
	asObject(t, set["sub_applications"])["pattern"] = "^(oops"
	if r := polo.Do(nil, "POST", "/_polo_/api/configuration/sub-applications/test", map[string]interface{}{"template": set}, "Cookie", admin); r.StatusCode != 422 {
		t.Errorf("an invalid pattern = %d %s", r.StatusCode, r.Body)
	}

	// Access: the template, then its sub-applications, which inherit its roles but where they set theirs
	access := do("GET", "/_polo_/api/access", nil)
	byName := map[string]object{}
	for _, a := range asArray(t, access["applications"]) {
		byName[asObject(t, a)["name"].(string)] = asObject(t, a)
	}
	if byName["guides"]["isTemplate"] != true || byName["guide a"]["template"] != "guides" || byName["guide a"]["folder"] != "Docs/a" {
		t.Fatalf("access = %v", access["applications"])
	}
	if anonymous := asObject(t, asObject(t, byName["guide b"]["roles"])["anonymous"]); anonymous["set"] != true {
		t.Errorf("guide b's own anonymous = %v", anonymous)
	}
	do("PUT", "/_polo_/api/access/applications/guide%20a", map[string]interface{}{"roles": map[string]interface{}{"viewer": []string{"use"}}})
	content, _ := os.ReadFile(filepath.Join(polo.Home, "polo.yml"))
	mustContain(t, "polo.yml", string(content), "      applications:\n        Docs/b:\n          roles:\n            anonymous: []\n        Docs/a:\n          roles:\n            viewer: [use]\n")
	polotest.Eventually(t, 10*time.Second, "guide a's own viewer", func() bool {
		for _, a := range asArray(t, do("GET", "/_polo_/api/access", nil)["applications"]) {
			if item := asObject(t, a); item["name"] == "guide a" {
				return asObject(t, asObject(t, item["roles"])["viewer"])["set"] == true
			}
		}
		return false
	})
}
