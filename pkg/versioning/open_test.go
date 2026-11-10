package versioning

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// countedIndexes counts the reads of the pack indexes that reach the filesystem
type countedIndexes struct {
	billy.Filesystem
	reads *int
}

func (c countedIndexes) Open(name string) (billy.File, error) {
	file, err := c.Filesystem.Open(name)
	if err != nil || !strings.HasSuffix(name, ".idx") {
		return file, err
	}
	return &countedFile{file, c.reads}, nil
}

func (c countedIndexes) Chroot(path string) (billy.Filesystem, error) {
	chrooted, err := c.Filesystem.Chroot(path)
	return countedIndexes{chrooted, c.reads}, err
}

type countedFile struct {
	billy.File
	reads *int
}

func (f *countedFile) Read(p []byte) (int, error) {
	*f.reads++
	return f.File.Read(p)
}

// packed is a repository of a few commits, all in one pack
func packed(t *testing.T) (folder string, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	folder = t.TempDir()
	runGit(t, folder, "init", "-q", "-b", "main")
	for i := range 12 {
		os.WriteFile(filepath.Join(folder, "file.txt"), []byte(fmt.Sprint(i)), 0644)
		runGit(t, folder, "add", ".")
		runGit(t, folder, "commit", "-q", "-m", fmt.Sprintf("commit %d", i))
	}
	runGit(t, folder, "tag", "-a", "release", "-m", "a release")
	runGit(t, folder, "gc", "-q")
	if packs, _ := filepath.Glob(filepath.Join(folder, ".git", "objects", "pack", "*.idx")); len(packs) != 1 {
		t.Fatalf("the repository has %d packs, want 1", len(packs))
	}
	return folder, runGit(t, folder, "rev-parse", "HEAD")
}

// go-git reads an index 4 bytes at a time (256 reads for its first table alone): through
// openRepository the file is read in a few
func TestOpenRepositoryReadsThePackIndexesThroughABuffer(t *testing.T) {
	folder, head := packed(t)

	reads := 0
	repo, err := openWorktree(countedIndexes{osfs.New(folder), &reads})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	commit, err := repo.CommitObject(plumbing.NewHash(head))
	if err != nil {
		t.Fatalf("the head commit: %v", err)
	}
	if commit.Message != "commit 11\n" {
		t.Fatalf("the head commit says %q", commit.Message)
	}
	if reads == 0 || reads > 8 {
		t.Fatalf("the pack index took %d reads of its file, want a few", reads)
	}
}

// What Polo reads of a repository is what go-git's own PlainOpen reads
func TestOpenRepositoryReadsWhatPlainOpenDoes(t *testing.T) {
	folder, head := packed(t)

	read := func(repo *git.Repository, err error) string {
		t.Helper()
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		lines := []string{}
		refs, err := repo.References()
		if err != nil {
			t.Fatalf("the refs: %v", err)
		}
		refs.ForEach(func(ref *plumbing.Reference) error {
			lines = append(lines, ref.String())
			return nil
		})
		commit, err := repo.CommitObject(plumbing.NewHash(head))
		if err != nil {
			t.Fatalf("the head commit: %v", err)
		}
		for range 12 {
			lines = append(lines, commit.Hash.String()+" "+commit.Message)
			if commit.NumParents() == 0 {
				break
			}
			if commit, err = commit.Parent(0); err != nil {
				t.Fatalf("a parent: %v", err)
			}
		}
		tag, err := repo.Tag("release")
		if err != nil {
			t.Fatalf("the tag: %v", err)
		}
		object, err := repo.TagObject(tag.Hash())
		if err != nil {
			t.Fatalf("the tag object: %v", err)
		}
		return strings.Join(append(lines, object.Message), "\n")
	}
	want := read(git.PlainOpen(folder))
	if got := read(openRepository(folder)); got != want {
		t.Fatalf("openRepository reads\n%s\nPlainOpen reads\n%s", got, want)
	}

	// A bare repository, and no repository, as go-git opens them
	bare := filepath.Join(t.TempDir(), "bare.git")
	runGit(t, folder, "clone", "-q", "--bare", folder, bare)
	if _, err := openRepository(bare); err != nil {
		t.Fatalf("a bare repository: %v", err)
	}
	if _, err := openRepository(t.TempDir()); err != git.ErrRepositoryNotExists {
		t.Fatalf("a folder without a repository: %v, want %v", err, git.ErrRepositoryNotExists)
	}
}

// A file read through the buffer is at the place its Seek says
func TestBufferedIndexFileSeeks(t *testing.T) {
	folder := t.TempDir()
	content := strings.Repeat("0123456789", 10)
	os.WriteFile(filepath.Join(folder, "pack.idx"), []byte(content), 0644)
	file, err := bufferedIndexes{osfs.New(folder)}.Open("pack.idx")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer file.Close()
	if _, buffered := file.(*bufferedFile); !buffered {
		if _, buffered = file.(*sizedBufferedFile); !buffered {
			t.Fatalf("the index is a %T, not read through a buffer", file)
		}
	}
	next := func(n int) string {
		t.Helper()
		p := make([]byte, n)
		if _, err := io.ReadFull(file, p); err != nil {
			t.Fatalf("read: %v", err)
		}
		return string(p)
	}
	if got := next(4); got != "0123" {
		t.Fatalf("the first bytes are %q", got)
	}
	if position, err := file.Seek(3, io.SeekCurrent); err != nil || position != 7 {
		t.Fatalf("seek from the current place: %d, %v, want 7", position, err)
	}
	if got := next(4); got != "7890" {
		t.Fatalf("after the seek: %q", got)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("seek to the start: %v", err)
	}
	if got := next(12); got != "012345678901" {
		t.Fatalf("from the start again: %q", got)
	}
}
