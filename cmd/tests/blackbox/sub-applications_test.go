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
