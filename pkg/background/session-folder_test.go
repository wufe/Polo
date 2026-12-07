package background

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

const folderTestCommit = "0683df49c0c2006925f841c0836f0066a539d161"

func writeTree(t *testing.T, files ...string) {
	t.Helper()
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(file), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A session's folder is moved aside before its files go, with what earlier removals left
func TestRemoveFolderMovesItAsideFirst(t *testing.T) {
	parent := t.TempDir()
	folder := filepath.Join(parent, folderTestCommit)
	writeTree(t,
		filepath.Join(folder, ".git", "HEAD"),
		filepath.Join(folder, "node_modules", "a", "index.js"),
		filepath.Join(parent, "_base", ".git", "HEAD"),
		filepath.Join(parent, removedFolderPrefix+"older-1", "file"),
	)
	if err := removeFolder(folder); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(parent)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != "_base" {
		t.Fatalf("left in the application's folder: %v", names)
	}
	if err := removeFolder(folder); err != nil {
		t.Fatalf("a folder already gone: %v", err)
	}
}

func folderTestSessions(t *testing.T) (*storage.Session, *models.Session, *models.Session) {
	t.Helper()
	mutexBuilder := func() utils.RWLocker { return &sync.RWMutex{} }
	logger := logging.Discard()
	sessions := storage.NewSession(storage.NewMemoryDB(), mutexBuilder, logger)
	stopped := testSession(t, "00000000-0000-0000-0000-0000000000f1")
	stopped.CommitID = folderTestCommit
	stopped.SetStatus(models.SessionStatusStopped)
	again := models.NewSessionBuilder(mutexBuilder, logger, &models.RootConfiguration{}).
		Build(&models.Session{UUID: "00000000-0000-0000-0000-0000000000f2", Application: stopped.Application, Checkout: "main", CommitID: folderTestCommit, Status: models.SessionStatusStarting})
	sessions.Add(stopped)
	sessions.Add(again)
	return sessions, stopped, again
}

// Stopped, then started again at the same commit: the new session checks out the same folder,
// which the old one leaves to it
func TestCleanKeepsTheFolderOfASessionOfTheSameCommit(t *testing.T) {
	sessions, stopped, again := folderTestSessions(t)
	worker := &SessionCleanWorker{sessionStorage: sessions}
	stopped.Folder = filepath.Join(t.TempDir(), folderTestCommit)
	writeTree(t, filepath.Join(stopped.Folder, ".git", "HEAD"))

	worker.removeSessionFolder(stopped)
	if !exists(stopped.Folder) {
		t.Fatal("deleted the folder of a session starting at the same commit")
	}
	again.SetStatus(models.SessionStatusStartFailed)
	worker.removeSessionFolder(stopped)
	if exists(stopped.Folder) {
		t.Fatal("kept the folder with no session alive at its commit")
	}
	// A session whose checkout failed before its folder was known deletes nothing
	stopped.Folder = ""
	worker.removeSessionFolder(stopped)
}

// A session of the same commit that stopped and was not cleaned yet still needs the folder: its
// clean commands run there, and its retry (a failed health check) starts there again. The last
// one cleaned deletes it
func TestCleanKeepsTheFolderOfASessionOfTheSameCommitNotCleanedYet(t *testing.T) {
	sessions, stopped, again := folderTestSessions(t)
	worker := &SessionCleanWorker{sessionStorage: sessions}
	stopped.Folder = filepath.Join(t.TempDir(), folderTestCommit)
	again.Folder = stopped.Folder
	writeTree(t, filepath.Join(stopped.Folder, ".git", "HEAD"))

	again.SetStatus(models.SessionStatusStopping)
	worker.removeSessionFolder(stopped)
	if !exists(stopped.Folder) {
		t.Fatal("deleted the folder of a session of the same commit still to be cleaned")
	}
	again.SetStatus(models.SessionStatusStopped)
	worker.removeSessionFolder(again)
	if exists(stopped.Folder) {
		t.Fatal("the last session cleaned kept the folder")
	}

	// Another commit, or other paths, is another folder
	writeTree(t, filepath.Join(stopped.Folder, ".git", "HEAD"))
	again.SetStatus(models.SessionStatusStopping)
	again.SetPaths([]string{"guide"})
	worker.removeSessionFolder(stopped)
	if exists(stopped.Folder) {
		t.Fatal("kept the folder for a session checked out with other paths")
	}
}

// gitRecorder records the clones and makes their .git
type gitRecorder struct {
	versioning.GitClient
	clones []string
}

func (g *gitRecorder) Clone(baseFolder string, outputFolder string, remote string, opts ...versioning.GitCloneOpt) error {
	g.clones = append(g.clones, outputFolder)
	if err := os.MkdirAll(filepath.Join(baseFolder, outputFolder, ".git"), 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(baseFolder, outputFolder, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0644)
}
func (g *gitRecorder) FetchAll(string, ...versioning.GitFetchAllOpt) error           { return nil }
func (g *gitRecorder) HardReset(string, string, ...versioning.GitHardResetOpt) error { return nil }
func (g *gitRecorder) Sparse(string, []string, ...versioning.GitSparseOpt) error     { return nil }
func (g *gitRecorder) UpdateSubmodules(string, []string, ...versioning.GitSubmodulesOpt) error {
	return nil
}

// A folder a removal left without its .git is cloned again, not fetched in: git would take the
// repository around the sessions folder for it
func TestAFolderWithoutGitIsClonedAgain(t *testing.T) {
	_, _, session := folderTestSessions(t)
	appFolder := t.TempDir()
	session.Application.SetFolder(appFolder)
	folder := filepath.Join(appFolder, folderTestCommit)
	writeTree(t, filepath.Join(folder, "node_modules", "left", "index.js"))
	os.MkdirAll(filepath.Join(folder, ".git"), 0755) // its HEAD gone already

	git := &gitRecorder{}
	worker := NewSessionFilesystemWorker(git, nil)
	got, err := worker.buildStructureCloning(session, folderTestCommit)
	if err != nil {
		t.Fatal(err)
	}
	if got != folder || len(git.clones) != 1 {
		t.Fatalf("folder %s, clones %v", got, git.clones)
	}
	if exists(filepath.Join(folder, "node_modules")) {
		t.Fatal("the files of the half-deleted folder are still there")
	}

	// A clone is fetched in, as before
	if _, err := worker.buildStructureCloning(session, folderTestCommit); err != nil || len(git.clones) != 1 {
		t.Fatalf("cloned a clone again: %v, %v", err, git.clones)
	}
}
