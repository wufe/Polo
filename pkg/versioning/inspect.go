package versioning

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wufe/polo/pkg/utils"
)

// Inspector reads the branches, folders and files of a remote without an application: what the
// administration's Detect and the sub-applications look at. Each remote has a bare clone of its
// own in the inspector's folder, with the commits and the trees only when the remote serves
// partial clones (the contents it reads come on demand), fetched again when it is opened.
type Inspector struct {
	folder string
	mu     sync.Mutex
	clones map[string]*inspectedClone
}

type inspectedClone struct {
	mu        sync.Mutex
	fetchedAt time.Time
}

// inspectTimeout bounds a clone or a fetch of an inspected remote
var inspectTimeout = 5 * time.Minute

// inspectRefresh is how long a fetch stays fresh: the Detect of a page and its tester ask often
var inspectRefresh = 10 * time.Second

// inspectMaxFile is the largest file Read returns
const inspectMaxFile = 1 << 20

// NewInspector keeps its clones in folder (created when first needed)
func NewInspector(folder string) *Inspector {
	return &Inspector{folder: folder, clones: map[string]*inspectedClone{}}
}

// InspectedRepository is a remote as its clone has it now
type InspectedRepository struct {
	dir         string
	credentials *Credentials
}

// InspectedEntry is a file or a folder of a tree
type InspectedEntry struct {
	Name   string `json:"name"`
	Folder bool   `json:"folder"`
}

// ErrUnknownBranch is a branch the remote does not have
var ErrUnknownBranch = errors.New("the remote has no branch of that name")

// Open clones the remote (once), or fetches it (when its clone is older than a few seconds), and
// returns what it holds. The credentials sign in to an http(s) remote, as an application's do
func (i *Inspector) Open(remote string, credentials *Credentials) (*InspectedRepository, error) {
	if strings.TrimSpace(remote) == "" {
		return nil, errors.New("no remote")
	}
	// A remote is never an option of git
	if strings.HasPrefix(remote, "-") {
		return nil, fmt.Errorf("%s is not a remote", utils.RedactSecrets(remote))
	}
	sum := sha256.Sum256([]byte(remote))
	key := hex.EncodeToString(sum[:])[:16]
	i.mu.Lock()
	clone, ok := i.clones[key]
	if !ok {
		clone = &inspectedClone{}
		i.clones[key] = clone
	}
	i.mu.Unlock()
	clone.mu.Lock()
	defer clone.mu.Unlock()

	if credentials != nil {
		credentials = &Credentials{Remote: remote, Username: credentials.Username, Password: credentials.Password}
	}
	repository := &InspectedRepository{dir: filepath.Join(i.folder, key), credentials: credentials}
	if _, err := os.Stat(filepath.Join(repository.dir, "HEAD")); err != nil {
		if err := os.MkdirAll(i.folder, 0755); err != nil {
			return nil, err
		}
		os.RemoveAll(repository.dir)
		args := []string{"clone", "--bare", "--quiet"}
		if !IsLocalRemote(remote) {
			args = append(args, "--filter=blob:none")
		}
		args = append(args, "--", remote, repository.dir)
		if _, err := repository.git(i.folder, args...); err != nil {
			os.RemoveAll(repository.dir)
			return nil, err
		}
		clone.fetchedAt = time.Now()
		return repository, nil
	}
	if time.Since(clone.fetchedAt) > inspectRefresh {
		if _, err := repository.git(repository.dir, "fetch", "--quiet", "--prune", "origin", "+refs/heads/*:refs/heads/*"); err != nil {
			return nil, err
		}
		clone.fetchedAt = time.Now()
	}
	return repository, nil
}

// git runs a git command in dir, within inspectTimeout; its error says what git printed, the
// secrets of URLs masked
func (r *InspectedRepository) git(dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	cmd := gitCommand(dir, true, r.credentials, args...)
	command := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	command.Dir, command.Env = cmd.Dir, cmd.Env
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return nil, errors.New(utils.RedactSecrets(message))
	}
	return stdout.Bytes(), nil
}

// Branches are the branches of the remote, sorted
func (r *InspectedRepository) Branches() ([]string, error) {
	output, err := r.git(r.dir, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	branches := []string{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line != "" {
			branches = append(branches, line)
		}
	}
	slices.Sort(branches)
	return branches, nil
}

// DefaultBranch is the branch the remote's HEAD names ("" when it names none)
func (r *InspectedRepository) DefaultBranch() string {
	output, err := r.git(r.dir, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// ref is the full name of a branch of the remote, checked against its branches: a name from a
// request never reaches git as an option or a revision expression
func (r *InspectedRepository) ref(branch string) (string, error) {
	branches, err := r.Branches()
	if err != nil {
		return "", err
	}
	if !slices.Contains(branches, branch) {
		return "", fmt.Errorf("%w: %s", ErrUnknownBranch, branch)
	}
	return "refs/heads/" + branch, nil
}

// Commit is the commit a branch points to
func (r *InspectedRepository) Commit(branch string) (string, error) {
	ref, err := r.ref(branch)
	if err != nil {
		return "", err
	}
	output, err := r.git(r.dir, "rev-parse", ref)
	return strings.TrimSpace(string(output)), err
}

// Folders are every folder of a branch, from its root (apps, apps/web…)
func (r *InspectedRepository) Folders(branch string) ([]string, error) {
	ref, err := r.ref(branch)
	if err != nil {
		return nil, err
	}
	output, err := r.git(r.dir, "ls-tree", "-r", "-d", "-z", "--name-only", ref)
	if err != nil {
		return nil, err
	}
	folders := []string{}
	for _, name := range strings.Split(string(output), "\x00") {
		if name != "" {
			folders = append(folders, name)
		}
	}
	return folders, nil
}

// Entries are the files and folders directly in a folder of a branch ("" its root); none when the
// folder is not there
func (r *InspectedRepository) Entries(branch string, folder string) ([]InspectedEntry, error) {
	ref, err := r.ref(branch)
	if err != nil {
		return nil, err
	}
	folder = strings.Trim(folder, "/")
	if strings.Contains(folder, "..") {
		return nil, fmt.Errorf("%s is not a folder of the repository", folder)
	}
	args := []string{"ls-tree", "-z", ref}
	if folder != "" {
		args = append(args, "--", folder+"/")
	}
	output, err := r.git(r.dir, args...)
	if err != nil {
		return nil, err
	}
	entries := []InspectedEntry{}
	for _, line := range strings.Split(string(output), "\x00") {
		// <mode> SP <type> SP <object> TAB <path>
		meta, name, found := strings.Cut(line, "\t")
		if !found {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) < 2 {
			continue
		}
		entries = append(entries, InspectedEntry{Name: path.Base(name), Folder: fields[1] == "tree"})
	}
	return entries, nil
}

// Read is a file of a branch (its contents come from the remote now, in a partial clone); nil
// when the branch has no such file
func (r *InspectedRepository) Read(branch string, file string) ([]byte, error) {
	ref, err := r.ref(branch)
	if err != nil {
		return nil, err
	}
	file = strings.Trim(file, "/")
	if file == "" || strings.Contains(file, "..") || strings.ContainsAny(file, "\x00\n") {
		return nil, fmt.Errorf("%s is not a file of the repository", file)
	}
	object := ref + ":" + file
	kind, err := r.git(r.dir, "cat-file", "-t", object)
	if err != nil || strings.TrimSpace(string(kind)) != "blob" {
		return nil, nil
	}
	size, err := r.git(r.dir, "cat-file", "-s", object)
	if err != nil {
		return nil, err
	}
	var n int
	fmt.Sscan(strings.TrimSpace(string(size)), &n)
	if n > inspectMaxFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", file, inspectMaxFile)
	}
	return r.git(r.dir, "cat-file", "blob", object)
}
