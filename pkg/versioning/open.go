package versioning

import (
	"bufio"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// packChanged tells a read that failed because the packs of the clone changed under it. go-git
// lists the packs of a repository once, when it is opened and first read, while git changes them:
// each fetch into a partial clone keeps its pack (it never unpacks a promisor pack), whose file
// git puts in place before its index, and the gc a fetch starts in the background replaces packs
// with one. Opened again, the repository lists them anew.
func packChanged(err error) bool {
	return errors.Is(err, dotgit.ErrPackfileNotFound)
}

// readAttempts is how many times a read that the packs changed under is made, a moment apart
const readAttempts = 3

const readRetryDelay = 100 * time.Millisecond

// readRepository opens the repository of folder and reads it: a read that the packs changed under
// is made again, on the repository opened again. Any other result is read's own.
func readRepository[T any](folder string, read func(*git.Repository) (T, error)) (T, error) {
	var result T
	var err error
	for attempt := 1; ; attempt++ {
		var repo *git.Repository
		if repo, err = openRepository(folder); err != nil {
			return result, err
		}
		if result, err = read(repo); !packChanged(err) || attempt == readAttempts {
			return result, err
		}
		time.Sleep(time.Duration(attempt) * readRetryDelay)
	}
}

// openRepository opens the repository of a folder to read it, as git.PlainOpen does, but
// for the indexes of its packs, read through a buffer: go-git decodes an index with a read
// of the file for each entry of its tables (4 bytes at a time: about a thousand system
// calls per pack), each time a repository is opened, and Polo opens a clone at every fetch,
// for a commit, for the graph.
func openRepository(folder string) (*git.Repository, error) {
	absolute, err := filepath.Abs(folder)
	if err != nil {
		return nil, err
	}
	worktree := osfs.New(absolute)
	if info, err := worktree.Stat(git.GitDirName); err != nil || !info.IsDir() {
		// No .git folder (a bare repository, a worktree's .git file, nothing): go-git's own way
		return git.PlainOpen(folder)
	}
	return openWorktree(worktree)
}

// openWorktree opens the repository whose .git folder is in worktree
func openWorktree(worktree billy.Filesystem) (*git.Repository, error) {
	dot, err := worktree.Chroot(git.GitDirName)
	if err != nil {
		return nil, err
	}
	return git.Open(filesystem.NewStorage(bufferedIndexes{dot}, cache.NewObjectLRUDefault()), worktree)
}

// indexBuffer is how much of a pack's index is read at a time: go-git asks for more than
// that in one read only for the big tables of a big index, which then skip the buffer
const indexBuffer = 64 * 1024

// bufferedIndexes is a .git folder whose pack indexes (objects/pack/*.idx) are read
// through a buffer; every other file is the filesystem's own
type bufferedIndexes struct {
	billy.Filesystem
}

func (b bufferedIndexes) Open(name string) (billy.File, error) {
	file, err := b.Filesystem.Open(name)
	if err != nil || !strings.HasSuffix(name, ".idx") {
		return file, err
	}
	buffered := &bufferedFile{File: file, reader: bufio.NewReaderSize(file, indexBuffer)}
	// go-git checks an index against the size of its file, when the file tells it
	if sized, ok := file.(interface{ Stat() (fs.FileInfo, error) }); ok {
		return &sizedBufferedFile{bufferedFile: buffered, stat: sized.Stat}, nil
	}
	return buffered, nil
}

func (b bufferedIndexes) Chroot(path string) (billy.Filesystem, error) {
	chrooted, err := b.Filesystem.Chroot(path)
	if err != nil {
		return nil, err
	}
	return bufferedIndexes{chrooted}, nil
}

// Capabilities are the filesystem's own: without them go-git takes the defaults
func (b bufferedIndexes) Capabilities() billy.Capability {
	return billy.Capabilities(b.Filesystem)
}

// bufferedFile reads its file through a buffer
type bufferedFile struct {
	billy.File
	reader *bufio.Reader
}

func (f *bufferedFile) Read(p []byte) (int, error) {
	return f.reader.Read(p)
}

// Seek moves the file, so what the buffer holds is no longer what comes next
func (f *bufferedFile) Seek(offset int64, whence int) (int64, error) {
	if whence == 1 {
		// From where the reader is, which is behind the file by what the buffer holds
		offset -= int64(f.reader.Buffered())
	}
	position, err := f.File.Seek(offset, whence)
	f.reader.Reset(f.File)
	return position, err
}

// sizedBufferedFile is a bufferedFile that tells its size, as its file does
type sizedBufferedFile struct {
	*bufferedFile
	stat func() (fs.FileInfo, error)
}

func (f *sizedBufferedFile) Stat() (fs.FileInfo, error) {
	return f.stat()
}
