package versioning

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/wufe/polo/pkg/execution"
)

// A session folder left without its .git (a removal that did not finish) is not taken for the
// repository around the sessions folder: Polo's fetch (+refs/*:refs/* --prune) and reset --hard
// would rewrite that one
func TestGitCommandsStayInTheirFolder(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	origin := filepath.Join(root, "origin")
	os.Mkdir(origin, 0755)
	runGit(t, origin, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(origin, "file.txt"), []byte("origin"), 0644)
	runGit(t, origin, "add", ".")
	runGit(t, origin, "commit", "-q", "-m", "origin")
	originHead := runGit(t, origin, "rev-parse", "HEAD")

	// The repository that holds the sessions folder, whose origin is another repository
	outer := filepath.Join(root, "outer")
	os.Mkdir(outer, 0755)
	runGit(t, outer, "init", "-q", "-b", "mine")
	os.WriteFile(filepath.Join(outer, "polo.yml"), []byte("applications: []"), 0644)
	runGit(t, outer, "add", ".")
	runGit(t, outer, "commit", "-q", "-m", "outer")
	runGit(t, outer, "remote", "add", "origin", origin)
	refs := runGit(t, outer, "for-each-ref")
	head := runGit(t, outer, "rev-parse", "HEAD")

	folder := filepath.Join(outer, "sessions", "app", originHead)
	os.MkdirAll(folder, 0755)
	os.WriteFile(filepath.Join(folder, "left.txt"), []byte("left"), 0644)

	client := NewCLIGitClient(execution.NewCommandRunner())
	if err := client.FetchAll(folder, WithFetchAllDisableTerminalPrompt(true)); err == nil {
		t.Error("fetched in a folder that is not a clone")
	}
	if err := client.HardReset(folder, originHead, WithHardResetDisableTerminalPrompt(true)); err == nil {
		t.Error("reset a folder that is not a clone")
	}
	if got := runGit(t, outer, "for-each-ref"); got != refs {
		t.Errorf("the refs of the repository around it changed:\n%s\nnow:\n%s", refs, got)
	}
	if got := runGit(t, outer, "rev-parse", "HEAD"); got != head {
		t.Errorf("the repository around it moved to %s", got)
	}
	if IsClone(folder) {
		t.Error("a folder without .git taken for a clone")
	}
	if !IsClone(origin) {
		t.Error("a clone not taken for one")
	}
}
