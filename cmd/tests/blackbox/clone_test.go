//go:build !windows

package blackbox

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// A remote Polo cannot clone when it starts (a git host down, a key not mounted yet)
// gets cloned once it can: the application used to stay loading until a restart
func TestApplicationIsClonedOnceItsRemoteIsThere(t *testing.T) {
	t.Parallel()
	fixedSince(t, "v1 never clones again an application it could not clone")
	remote := filepath.Join(t.TempDir(), "later")
	polo := polotest.Start(t, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    commands:
      start: []
      stop: []
`, remote)
	})
	e := &env{t: t, polo: polo}
	cloneError := func() bool {
		app := e.application("app")
		for _, n := range asArray(t, app["notifications"]) {
			if asObject(t, n)["type"] == "git_clone_error" {
				return true
			}
		}
		return false
	}
	polotest.Eventually(t, 15*time.Second, "the clone to fail", cloneError)
	if status := e.application("app")["status"]; status != "loading" {
		t.Fatalf("status without a repository = %v", status)
	}

	repo := polotest.NewRepository(t, map[string]string{"README.md": "late\n"})
	if err := os.Rename(repo.Path, remote); err != nil {
		t.Fatal(err)
	}
	e.waitForApp("app")
	if cloneError() {
		t.Fatalf("the clone error is still there: %v", e.application("app")["notifications"])
	}
}
