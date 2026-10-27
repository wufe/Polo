//go:build !windows

package blackbox

import (
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// The files of a monorepo: two applications, two packages, and what a build at the root needs
var monorepo = map[string]string{
	"package.json":             "{}\n",
	"apps/README.md":           "the applications\n",
	"apps/web/index.txt":       "web 1\n",
	"apps/api/api.txt":         "api 1\n",
	"packages/ui/ui.txt":       "ui 1\n",
	"packages/other/other.txt": "other 1\n",
}

const pathsConfiguration = "paths:\n  - apps/web\n  - packages/ui\n"

// The checkout of apps/web and packages/ui: the root, the paths, and the files directly in
// the folders above them
var (
	inPaths  = []string{"README.md", "apps/README.md", "apps/web/index.txt", "build.sh", "package.json", "packages/ui/ui.txt"}
	outPaths = []string{"apps/api/api.txt", "packages/other/other.txt"}
)

// servedOverFile makes the repository a remote that partial clones work with: git ignores
// --filter for a folder (it hard-links it), and file:// serves one only when it allows filters
func servedOverFile(repo *polotest.Repository) {
	repo.Git("config", "uploadpack.allowFilter", "true")
}

func fileRemote(apps ...polotest.App) func(remote string) []polotest.App {
	return func(remote string) []polotest.App {
		for i := range apps {
			apps[i].Remote = "file://" + remote
		}
		return apps
	}
}

// filesIn are the files of a checkout, from its root, without .git
func filesIn(t *testing.T, folder string) []string {
	t.Helper()
	files := []string{}
	err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			// A submodule's is a file: SkipDir there would skip the rest of its folder
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(folder, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// assertCheckout fails unless folder holds every file of in and none of out
func assertCheckout(t *testing.T, folder string, in []string, out []string) {
	t.Helper()
	files := filesIn(t, folder)
	for _, file := range in {
		if !slices.Contains(files, file) {
			t.Errorf("%s is missing from %s: %v", file, folder, files)
		}
	}
	for _, file := range out {
		if slices.Contains(files, file) {
			t.Errorf("%s should not be in %s: %v", file, folder, files)
		}
	}
}

// missingContents counts the objects a clone lacks: the contents a partial clone left out
func missingContents(t *testing.T, folder string) int {
	t.Helper()
	cmd := exec.Command("git", "rev-list", "--objects", "--missing=print", "--all")
	cmd.Dir = folder
	// Counting must not fetch them
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rev-list in %s: %v\n%s", folder, err, out)
	}
	count := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "?") {
			count++
		}
	}
	return count
}

// builtSession creates a session of checkout, waits until it serves and returns it as the
// status lists it (its folder included)
func (e *env) builtSession(checkout string) object {
	e.t.Helper()
	uuid := e.createSession(checkout, "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	for _, s := range e.aliveSessions() {
		if s["uuid"] == uuid {
			return s
		}
	}
	e.t.Fatalf("session %s is not alive", uuid)
	return nil
}

func (e *env) graph() object {
	e.t.Helper()
	r := e.polo.Get("/_polo_/api/application/app/graph", e.auth...)
	if r.StatusCode != http.StatusOK {
		e.t.Fatalf("graph: %d %s", r.StatusCode, r.Body)
	}
	return asObject(e.t, result(e.t, r))
}

// graphCommit is a commit of a ref of the graph, nil when not there (yet)
func (e *env) graphCommit(ref string, hash string) object {
	e.t.Helper()
	for _, r := range asArray(e.t, e.graph()["refs"]) {
		o := asObject(e.t, r)
		if o["name"] != ref {
			continue
		}
		for _, c := range asArray(e.t, o["commits"]) {
			if commit := asObject(e.t, c); commit["hash"] == hash {
				return commit
			}
		}
	}
	return nil
}

// never fails if condition becomes true within d
func never(t *testing.T, d time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if condition() {
			t.Fatalf("%s", what)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestPathsCheckOutOnlyTheirFolders(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo, prepare: servedOverFile,
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true, Extra: pathsConfiguration})})

	session := e.builtSession("main")
	folder := session["folder"].(string)
	assertCheckout(t, folder, inPaths, outPaths)

	// Partial clones: commits and trees, and only the contents the checkouts needed
	if missingContents(t, folder) < len(outPaths) {
		t.Errorf("the session's clone has the contents of files outside the paths")
	}
	base := filepath.Join(e.polo.Home, ".sessions", "app", "_base")
	if missingContents(t, base) < len(outPaths) {
		t.Errorf("_base has the contents of files outside the paths")
	}
	if pathsOf := asObject(t, e.application("app")["configuration"])["paths"]; len(asArray(t, pathsOf)) != 2 {
		t.Errorf("configuration.paths = %v", pathsOf)
	}
	if g := e.graph(); len(asArray(t, g["paths"])) != 2 {
		t.Errorf("graph.paths = %v", g["paths"])
	}
}

// A remote that is a folder of this machine: git copies it whole (hard links), so only the
// checkout is limited
func TestPathsWithAFolderAsRemote(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo,
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: pathsConfiguration}}
		}})

	session := e.builtSession("main")
	folder := session["folder"].(string)
	assertCheckout(t, folder, inPaths, outPaths)
	if missing := missingContents(t, folder); missing != 0 {
		t.Errorf("a clone of a folder is never partial: %d objects missing", missing)
	}
}

func TestWatchedBranchesRebuildOnlyForChangesUnderPaths(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo,
		prepare: func(repo *polotest.Repository) {
			servedOverFile(repo)
			repo.Commit("dev", "Dev branch", map[string]string{"apps/web/index.txt": "web dev\n"})
		},
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true,
			Extra: pathsConfiguration + "fetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true"})})

	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	sessionAt := func(commit string) bool {
		for _, s := range e.aliveSessions() {
			if s["commitID"] == commit {
				return true
			}
		}
		return false
	}

	// Two commits outside the paths, fetched together: the running session keeps serving
	outside1 := e.repo.Commit("dev", "The api", map[string]string{"apps/api/api.txt": "api 2\n"})
	outside2 := e.repo.Commit("dev", "Another package", map[string]string{"packages/other/other.txt": "other 2\n"})
	polotest.Eventually(t, 20*time.Second, "the commits on the board", func() bool {
		return e.graphCommit("dev", outside2) != nil
	})
	never(t, 4*time.Second, "a commit outside the paths was built", func() bool {
		return sessionAt(outside1) || sessionAt(outside2)
	})
	for _, commit := range []string{outside1, outside2} {
		if c := e.graphCommit("dev", commit); c["touchesPaths"] != false {
			t.Fatalf("touchesPaths of %s = %v", commit, c["touchesPaths"])
		}
	}
	if s := e.sessionByCheckout("dev"); s == nil || s["uuid"] != first["uuid"] {
		t.Fatalf("the session of dev changed: %v", s)
	}

	// Under a path: built, and it replaces the first one
	inside := e.repo.Commit("dev", "The web app", map[string]string{"apps/web/index.txt": "web 2\n"})
	polotest.Eventually(t, 90*time.Second, "a commit under the paths to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == inside && s["status"] == "started"
	})
	if c := e.graphCommit("dev", inside); c["touchesPaths"] != true {
		t.Fatalf("touchesPaths of %s = %v", inside, c["touchesPaths"])
	}
	// A file at the root too
	root := e.repo.Commit("dev", "The lockfile", map[string]string{"package.json": "{\"v\": 2}\n"})
	polotest.Eventually(t, 90*time.Second, "a commit changing a root file to be built", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["commitID"] == root && s["status"] == "started"
	})

	// Any commit can still be built by hand
	byHand := e.builtSession(outside1)
	assertCheckout(t, byHand["folder"].(string), inPaths, outPaths)
}

// recycle.replace: confirm holds a new commit's session until a switch: not for a commit that
// changes nothing under the paths, which is not built at all
func TestPathsHoldNoSessionForCommitsOutsideThem(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo,
		prepare: func(repo *polotest.Repository) {
			servedOverFile(repo)
			repo.Commit("dev", "Dev branch", map[string]string{"apps/web/index.txt": "web dev\n"})
		},
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true, StartHealthchecking: true,
			Extra: pathsConfiguration + "fetch:\n  interval: 1\nrecycle:\n  replace: confirm\nbranches:\n  - test: ^dev$\n    watch: true"})})

	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["status"] == "started"
	})
	outside := e.repo.Commit("dev", "The api", map[string]string{"apps/api/api.txt": "api 2\n"})
	polotest.Eventually(t, 20*time.Second, "the commit on the board", func() bool {
		return e.graphCommit("dev", outside) != nil
	})
	never(t, 4*time.Second, "a session was held for a commit outside the paths", func() bool {
		for _, s := range e.aliveSessions() {
			if s["commitID"] == outside {
				return true
			}
		}
		return false
	})
}

// paths changed in the configuration of a running Polo apply to the sessions built next, and
// to the checkouts it keeps
func TestChangedPathsApplyToNewSessions(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo, prepare: servedOverFile,
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true, Extra: "fetch:\n  interval: 1\n" + pathsConfiguration})})
	first := e.builtSession("main")
	firstFolder := first["folder"].(string)
	assertCheckout(t, firstFolder, inPaths, outPaths)

	file := filepath.Join(e.polo.Home, "polo.yml")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.NewReplacer("- apps/web", "- apps/api", "- packages/ui", "- packages/other").Replace(string(content))
	if err := os.WriteFile(file, []byte(changed), 0644); err != nil {
		t.Fatal(err)
	}
	polotest.Eventually(t, 20*time.Second, "the new paths in the configuration", func() bool {
		paths, _ := asObject(t, e.application("app")["configuration"])["paths"].([]interface{})
		return len(paths) == 2 && paths[0] == "apps/api"
	})

	commit := e.repo.Commit("main", "Later", map[string]string{"apps/api/api.txt": "api 2\n"})
	polotest.Eventually(t, 20*time.Second, "the new commit fetched", func() bool {
		return e.graphCommit("main", commit) != nil
	})
	second := e.builtSession(commit)
	assertCheckout(t, second["folder"].(string),
		[]string{"package.json", "apps/README.md", "apps/api/api.txt", "packages/other/other.txt"},
		[]string{"apps/web/index.txt", "packages/ui/ui.txt"})
	if second["uuid"] == first["uuid"] {
		t.Fatal("no new session")
	}

	// _base follows too: its sparse checkout is the new one
	base := filepath.Join(e.polo.Home, ".sessions", "app", "_base")
	patterns, err := os.ReadFile(filepath.Join(base, ".git", "info", "sparse-checkout"))
	if err != nil || !strings.Contains(string(patterns), "/apps/api/") || strings.Contains(string(patterns), "/apps/web/") {
		t.Fatalf("_base patterns: %v\n%s", err, patterns)
	}

	// Removed: the whole repository again
	if err := os.WriteFile(file, content[:strings.Index(string(content), "    paths:")], 0644); err != nil {
		t.Fatal(err)
	}
	polotest.Eventually(t, 20*time.Second, "no paths in the configuration", func() bool {
		_, has := asObject(t, e.application("app")["configuration"])["paths"]
		return !has
	})
	whole := e.repo.Commit("main", "Whole", map[string]string{"packages/ui/ui.txt": "ui 2\n"})
	polotest.Eventually(t, 20*time.Second, "the commit fetched", func() bool {
		return e.graphCommit("main", whole) != nil
	})
	assertCheckout(t, e.builtSession(whole)["folder"].(string), append(inPaths, outPaths...), nil)
	if _, err := os.Stat(filepath.Join(base, ".git", "info", "sparse-checkout")); !os.IsNotExist(err) {
		t.Fatalf("_base is still sparse: %v", err)
	}
	// and has every content again, so nothing of it waits on the remote
	if missing := missingContents(t, base); missing != 0 {
		t.Fatalf("_base still misses %d contents", missing)
	}
}

// Submodules under the paths are checked out (at the session's commit), the others are not cloned
func TestPathsCheckOutOnlyTheSubmodulesUnderThem(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	sub := polotest.NewRepository(t, map[string]string{"sub.txt": "sub\n"})
	e := startEnv(t, envOptions{files: monorepo,
		prepare: func(repo *polotest.Repository) {
			servedOverFile(repo)
			repo.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", sub.Path, "apps/web/vendor")
			repo.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", sub.Path, "apps/api/vendor")
			repo.Git("commit", "-q", "-m", "Submodules")
		},
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true, Extra: pathsConfiguration}),
		// Submodules of local folders: git refuses them unless the file protocol is allowed
		env: []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=protocol.file.allow", "GIT_CONFIG_VALUE_0=always"}})
	session := e.builtSession("main")
	folder := session["folder"].(string)
	assertCheckout(t, folder, []string{"apps/web/vendor/sub.txt", ".gitmodules"}, []string{"apps/api/vendor/sub.txt"})
	if _, err := os.Stat(filepath.Join(folder, ".git", "modules", "apps", "api")); !os.IsNotExist(err) {
		t.Fatalf("the submodule outside the paths was cloned: %v", err)
	}
}

const watchedDev = "fetch:\n  interval: 1\nbranches:\n  - test: ^dev$\n    watch: true\npaths:\n  - apps/web\n"

// setPaths rewrites the paths of the configuration (watchedDev's) and waits for Polo to read them
func (e *env) setPaths(paths ...string) {
	e.t.Helper()
	file := filepath.Join(e.polo.Home, "polo.yml")
	content, err := os.ReadFile(file)
	if err != nil {
		e.t.Fatal(err)
	}
	at := strings.Index(string(content), "    paths:")
	lines := []string{"    paths:"}
	for _, p := range paths {
		lines = append(lines, "      - "+p)
	}
	if err := os.WriteFile(file, []byte(string(content[:at])+strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		e.t.Fatal(err)
	}
	polotest.Eventually(e.t, 20*time.Second, "the new paths in the configuration", func() bool {
		got, _ := asObject(e.t, e.application("app")["configuration"])["paths"].([]interface{})
		return len(got) == len(paths)
	})
}

// A watched branch whose session was checked out with other paths than the configuration's is
// built again at the same commit, once, in a folder of its own: the replaced session takes its
// folder away when it stops, and the new one keeps serving
func TestWatchedBranchesFollowChangedPaths(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo,
		prepare: func(repo *polotest.Repository) {
			servedOverFile(repo)
			repo.Commit("dev", "Dev branch", map[string]string{"apps/web/index.txt": "web dev\n"})
		},
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true, Extra: watchedDev})})

	var first object
	polotest.Eventually(t, 60*time.Second, "the watched branch to start", func() bool {
		first = e.sessionByCheckout("dev")
		return first != nil && first["status"] == "started"
	})
	firstFolder := first["folder"].(string)
	assertCheckout(t, firstFolder, []string{"apps/web/index.txt"}, []string{"packages/ui/ui.txt"})

	e.setPaths("apps/web", "packages/ui")
	var second object
	polotest.Eventually(t, 90*time.Second, "the branch to be built again with the new paths", func() bool {
		second = e.sessionByCheckout("dev")
		return second != nil && second["uuid"] != first["uuid"] && second["status"] == "started"
	})
	if second["commitID"] != first["commitID"] {
		t.Fatalf("built at %v instead of %v", second["commitID"], first["commitID"])
	}
	e.waitForStatus(first["uuid"].(string), "stopped")
	polotest.Eventually(t, 20*time.Second, "the replaced session's folder to go", func() bool {
		_, err := os.Stat(firstFolder)
		return os.IsNotExist(err)
	})
	secondFolder := second["folder"].(string)
	if secondFolder == firstFolder {
		t.Fatalf("both sessions in %s", firstFolder)
	}
	assertCheckout(t, secondFolder, []string{"apps/web/index.txt", "packages/ui/ui.txt", "build.sh"}, nil)

	// Once, and a restart does not build it again either: the session keeps its paths
	stable := func(what string) {
		never(t, 4*time.Second, what, func() bool {
			s := e.sessionByCheckout("dev")
			return s != nil && s["uuid"] != second["uuid"]
		})
	}
	stable("the branch was built again with the same paths")
	e.polo.Restart()
	e.waitForApp("app")
	stable("the branch was built again after a restart")
}

// A watched branch whose build failed without a folder outside the paths is built again as
// soon as the folder is added to them, without waiting for a commit that touches it
func TestAFailedBuildIsRetriedWhenItsFolderJoinsThePaths(t *testing.T) {
	fixedSince(t, "paths are new in v2")
	t.Parallel()
	e := startEnv(t, envOptions{files: monorepo,
		prepare: func(repo *polotest.Repository) {
			servedOverFile(repo)
			repo.Commit("dev", "Dev branch", map[string]string{"apps/web/index.txt": "web dev\n"})
		},
		apps: fileRemote(polotest.App{Name: "app", IsDefault: true,
			ExtraCommands: []string{"test -f packages/ui/ui.txt"}, Extra: watchedDev})})

	failures := func() int {
		count := 0
		for _, f := range asArray(t, asObject(t, e.status()["failures"])["unacknowledged"]) {
			if asObject(t, f)["checkout"] == "dev" {
				count++
			}
		}
		return count
	}
	polotest.Eventually(t, 60*time.Second, "the build without packages/ui to fail", func() bool { return failures() == 1 })
	never(t, 3*time.Second, "the failed build was tried again with the same paths", func() bool {
		return failures() > 1 || e.sessionByCheckout("dev") != nil
	})

	e.setPaths("apps/web", "packages/ui")
	polotest.Eventually(t, 90*time.Second, "the branch to be built again, and start", func() bool {
		s := e.sessionByCheckout("dev")
		return s != nil && s["status"] == "started"
	})
	if failures() != 1 {
		t.Fatalf("%d failed builds, want the first one only", failures())
	}
}
