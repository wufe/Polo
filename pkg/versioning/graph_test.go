package versioning

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The graph of a repository with a branch at work, one merged with a merge commit,
// one fast-forwarded, an orphan and an annotated tag
func TestBuildGraph(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	commit := func(message string) string {
		os.WriteFile(filepath.Join(dir, "file"), []byte(message), 0644)
		runGit(t, dir, "add", "file")
		runGit(t, dir, "commit", "-q", "-m", message)
		return runGit(t, dir, "rev-parse", "HEAD")
	}
	runGit(t, dir, "init", "-q", "-b", "main")
	m1 := commit("m1")
	m2 := commit("m2")

	runGit(t, dir, "checkout", "-q", "-b", "feature/work")
	w1 := commit("w1")
	w2 := commit("w2")

	runGit(t, dir, "checkout", "-q", "-b", "fix/merged", m2)
	f1 := commit("f1")
	runGit(t, dir, "checkout", "-q", "main")
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge fix", "fix/merged")
	merge := runGit(t, dir, "rev-parse", "HEAD")
	m3 := commit("m3")

	runGit(t, dir, "branch", "chore/behind", m1)
	runGit(t, dir, "tag", "-a", "v1", "-m", "release v1", m2)

	runGit(t, dir, "checkout", "-q", "--orphan", "gh-pages")
	o1 := commit("o1")
	runGit(t, dir, "checkout", "-q", "main")

	tagObject := runGit(t, dir, "rev-parse", "v1")
	graph, err := BuildGraph(dir, GraphOptions{
		Main: "main",
		Branches: map[string]string{
			"main": m3, "feature/work": w2, "fix/merged": f1, "chore/behind": m1, "gh-pages": o1,
		},
		Tags:   map[string]string{"v1": tagObject},
		PerRef: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]GraphRef{}
	for _, r := range graph.Refs {
		refs[r.Name] = r
	}
	hashes := func(r GraphRef) string {
		s := []string{}
		for _, c := range r.Commits {
			s = append(s, c.Hash[:7])
		}
		return strings.Join(s, " ")
	}
	short := func(hs ...string) string {
		s := []string{}
		for _, h := range hs {
			s = append(s, h[:7])
		}
		return strings.Join(s, " ")
	}

	main := refs["main"]
	if hashes(main) != short(m1, m2, merge, m3) || main.More || main.Merged {
		t.Errorf("main: %s (more %v)", hashes(main), main.More)
	}
	if !main.Commits[2].Merge || main.Commits[3].Merge {
		t.Errorf("merge commits not marked: %+v", main.Commits)
	}

	work := refs["feature/work"]
	if hashes(work) != short(w1, w2) || work.Fork != m2 || work.Merged || work.More {
		t.Errorf("feature/work: %s fork %s merged %v", hashes(work), work.Fork, work.Merged)
	}

	fix := refs["fix/merged"]
	if hashes(fix) != short(f1) || fix.Fork != m2 || !fix.Merged || fix.MergedAt != merge {
		t.Errorf("fix/merged: %s fork %s merged %v at %s", hashes(fix), fix.Fork, fix.Merged, fix.MergedAt)
	}

	behind := refs["chore/behind"]
	if hashes(behind) != short(m1) || !behind.Merged || behind.Fork != "" {
		t.Errorf("chore/behind: %s merged %v fork %s", hashes(behind), behind.Merged, behind.Fork)
	}

	orphan := refs["gh-pages"]
	if hashes(orphan) != short(o1) || orphan.Fork != "" || orphan.Merged {
		t.Errorf("gh-pages: %s fork %s", hashes(orphan), orphan.Fork)
	}

	tag := refs["v1"]
	if !tag.Tag || tag.Head != m2 || hashes(tag) != short(m2) || !tag.Merged {
		t.Errorf("v1: %+v", tag)
	}

	// A short history: the older commits are left out
	graph, err = BuildGraph(dir, GraphOptions{Main: "main", Branches: map[string]string{"main": m3, "feature/work": w2}, PerRef: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range graph.Refs {
		if len(r.Commits) != 1 || !r.More {
			t.Errorf("%s with PerRef 1: %s more %v", r.Name, hashes(r), r.More)
		}
	}
}
