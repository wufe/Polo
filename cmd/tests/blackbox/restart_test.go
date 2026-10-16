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

// The test application must outlive Polo: it follows the test process instead
func survivingApps(remote string) []polotest.App {
	return []polotest.App{{Name: "app", Remote: remote, IsDefault: true,
		TestappFlags: fmt.Sprintf("-ppid %d", os.Getpid())}}
}

func TestAliveSessionsResumeAfterARestart(t *testing.T) {
	t.Parallel()
	e := startEnv(t, envOptions{apps: survivingApps})
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")

	e.polo.Restart()
	e.waitForApp("app")
	resumed := e.waitForStatus(uuid, "started")
	if resumed["killReason"] != "" {
		t.Fatalf("resumed session = %v", resumed)
	}
	if got := e.sessionByCheckout("main"); got == nil || got["alias"] != session["alias"] {
		t.Fatalf("after the restart: %v", got)
	}
}

// POLO_UPGRADE_FROM=/path/to/v1/polo: a session started by v1 (Badger) is resumed by v2 (SQLite)
func TestUpgradeFromV1KeepsAliveSessions(t *testing.T) {
	t.Parallel()
	old := os.Getenv("POLO_UPGRADE_FROM")
	if old == "" {
		t.Skip("POLO_UPGRADE_FROM names no v1 binary")
	}
	poloBinary, testapp := polotest.Binaries(t)
	repo := polotest.NewRepository(t, map[string]string{"build.sh": polotest.BuildScript})
	instance := polotest.StartBinary(t, old, func(port int, home string) string {
		return polotest.Configuration(port, home, testapp, nil, survivingApps(repo.Path)...)
	})
	e := &env{t: t, polo: instance, repo: repo, testapp: testapp}
	e.waitForApp("app")
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	time.Sleep(time.Second)

	instance.Restart(poloBinary)
	e.waitForApp("app")
	e.waitForStatus(uuid, "started")
	if _, err := os.Stat(filepath.Join(instance.Home, "polo.db")); err != nil {
		t.Fatalf("no SQLite database after the upgrade: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(instance.Home, "db.migrated-*"))
	if len(matches) != 1 {
		t.Fatalf("the v1 database was not kept aside: %v", matches)
	}
}
