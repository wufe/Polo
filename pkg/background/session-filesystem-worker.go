package background

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kennygrant/sanitize"
	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

// What sessions get of the repository with paths: git's sparse checkout of them (cone mode),
// in clones that are partial when the remote is not a folder of this machine: commits and
// trees, and only the contents of the files the checkout of the session holds. Its build
// commands still run from the root of the repository. See versioning/sparse.go.

type SessionFilesystemWorker struct {
	gitClient versioning.GitClient
	mediator  *Mediator
}

func NewSessionFilesystemWorker(gitClient versioning.GitClient, mediator *Mediator) *SessionFilesystemWorker {
	worker := &SessionFilesystemWorker{
		gitClient: gitClient,
		mediator:  mediator,
	}
	return worker
}

func (w *SessionFilesystemWorker) Start() {
	w.startAcceptingFSRequests()
}

func (w *SessionFilesystemWorker) startAcceptingFSRequests() {
	go func() {
		for {
			session := <-w.mediator.SessionFileSystem.RequestChan
			commitFolder, err := w.buildSessionCommitStructure(session)
			w.mediator.SessionFileSystem.ResponseChan <- &queues.SessionFilesystemResult{
				CommitFolder: commitFolder,
				Err:          err,
			}
		}
	}()
}

func (w *SessionFilesystemWorker) buildSessionCommitStructure(session *models.Session) (string, error) {
	conf := session.GetConfiguration()
	useFolderCopy := conf.UseFolderCopy

	session.LogInfo([]byte(fmt.Sprintf("Trying to build session commit structure in folder %s", session.Application.Folder)))
	checkout := commitFolderName(session.CommitID, session.GetPaths())

	if useFolderCopy {
		return w.buildStructureCopying(session, checkout)
	}
	return w.buildStructureCloning(session, checkout)
}

// commitFolderName is the folder of the sessions of a commit: <commit>, and with paths
// <commit>-<8 hex digits of their patterns>. A session checked out with other paths (they
// changed: the watch builds the branch again at the same commit) never shares the folder of the
// one it replaces, which goes with it when it stops, and which it would otherwise check out
// again under it while it still serves.
func commitFolderName(commit string, paths []string) string {
	name := sanitize.Name(commit)
	if len(paths) == 0 {
		return name
	}
	sum := sha1.Sum([]byte(versioning.ConePatterns(paths)))
	return name + "-" + hex.EncodeToString(sum[:4])
}

func (w *SessionFilesystemWorker) buildStructureCopying(session *models.Session, checkout string) (string, error) {

	conf := session.GetConfiguration()
	paths := session.GetPaths()
	applicationBaseFolder := session.Application.BaseFolder
	disableTerminalPrompt := *conf.DisableTerminalPrompt
	sessionCommitFolder := filepath.Join(session.Application.Folder, checkout)
	sessionCommit := session.CommitID

	// If the folder exists delete it: the condition was inverted, so stale
	// files from a previous build survived into the copy
	if _, err := os.Stat(sessionCommitFolder); err == nil {
		session.LogInfo([]byte(fmt.Sprintf("Removing folder %s", sessionCommitFolder)))
		err := os.RemoveAll(sessionCommitFolder)
		if err != nil {
			session.LogError([]byte(fmt.Sprintf("Error while deleting commit folder: %s", err.Error())))
			return "", err
		}
	}

	credentials := gitCredentials(conf)
	// The session's paths, if the last fetch applied others
	if err := w.gitClient.Sparse(
		applicationBaseFolder,
		paths,
		versioning.WithSparsePartial(partialClone(conf.Remote, paths)),
		versioning.WithSparseDisableTerminalPrompt(disableTerminalPrompt),
		versioning.WithSparseCredentials(credentials),
	); err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while applying the paths: %s", withGitHint(err, conf))))
		return "", err
	}

	session.LogInfo([]byte("Performing an hard reset to the selected commit"))
	err := w.gitClient.HardReset(
		applicationBaseFolder,
		sessionCommit,
		versioning.WithHardResetDisableTerminalPrompt(disableTerminalPrompt),
		versioning.WithHardResetCredentials(credentials),
	)
	if err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while performing hard reset: %s", withGitHint(err, conf))))
		return "", err
	}
	if err := w.updateSubmodules(session, applicationBaseFolder); err != nil {
		return "", err
	}

	// Copy directories except .git folder
	session.LogInfo([]byte(fmt.Sprintf("Copying files from %s to %s", applicationBaseFolder, sessionCommitFolder)))
	err = utils.CopyDir(applicationBaseFolder, sessionCommitFolder, func(fi os.FileInfo) bool {
		return fi.Name() != ".git"
	})

	if err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while copying source directory: %s", err.Error())))
		return "", err
	}

	return sessionCommitFolder, err
}

func (w *SessionFilesystemWorker) buildStructureCloning(session *models.Session, checkout string) (string, error) {

	var appFolder string
	session.Application.WithRLock(func(a *models.Application) {
		appFolder = a.Folder
	})
	conf := session.GetConfiguration()
	paths := session.GetPaths()
	appRemote := conf.Remote
	disableTerminalPrompt := *conf.DisableTerminalPrompt
	recurseSubmodules := *conf.RecurseSubmodules

	sessionCommitFolder := filepath.Join(appFolder, checkout)
	sessionCommit := session.CommitID
	credentials := gitCredentials(conf)

	// A folder without its .git (a removal that did not finish) is cloned again: git would take
	// the repository around the sessions folder for it, if any
	if _, err := os.Stat(sessionCommitFolder); err == nil && !versioning.IsClone(sessionCommitFolder) {
		session.LogWarn([]byte(fmt.Sprintf("%s is not a clone (its .git is gone): cloning it again", sessionCommitFolder)))
		if err := os.RemoveAll(sessionCommitFolder); err != nil {
			session.LogError([]byte(fmt.Sprintf("Error while deleting commit folder: %s", err.Error())))
			return "", err
		}
	}
	if _, err := os.Stat(sessionCommitFolder); os.IsNotExist(err) {
		session.LogInfo([]byte(fmt.Sprintf("Cloning from remote %s into %s", utils.RedactSecrets(appRemote), sessionCommitFolder)))
		err := w.gitClient.Clone(
			appFolder,
			checkout,
			appRemote,
			versioning.WithCloneDisableTerminalPrompt(disableTerminalPrompt),
			versioning.WithCloneRecurseSubmodules(recurseSubmodules),
			versioning.WithCloneCredentials(credentials),
			versioning.WithCloneSparse(paths, partialClone(appRemote, paths)),
		)
		if err != nil {
			session.LogError([]byte(fmt.Sprintf("Error while cloning: %s", withGitHint(err, conf))))
			return "", err
		}
	}

	session.LogInfo([]byte("Fetching from remote"))
	err := w.gitClient.FetchAll(
		sessionCommitFolder,
		versioning.WithFetchAllDisableTerminalPrompt(disableTerminalPrompt),
		versioning.WithFetchAllCredentials(credentials),
	)
	if err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while fetching from remote: %s", withGitHint(err, conf))))
		return "", err
	}

	session.LogInfo([]byte("Performing an hard reset to the selected commit"))
	err = w.gitClient.HardReset(
		sessionCommitFolder,
		sessionCommit,
		versioning.WithHardResetDisableTerminalPrompt(disableTerminalPrompt),
		versioning.WithHardResetCredentials(credentials),
	)
	if err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while performing hard reset: %s", withGitHint(err, conf))))
		return "", err
	}
	// A folder of this commit checked out with other paths (one cloned before the folders of
	// sessions with paths were named after them, see commitFolderName)
	if versioning.SparsePatterns(sessionCommitFolder) != versioning.ConePatterns(paths) {
		session.LogInfo([]byte("Applying the paths, changed since this folder was cloned"))
		err = w.gitClient.Sparse(
			sessionCommitFolder,
			paths,
			versioning.WithSparsePartial(partialClone(appRemote, paths)),
			versioning.WithSparseDisableTerminalPrompt(disableTerminalPrompt),
			versioning.WithSparseCredentials(credentials),
		)
		if err != nil {
			// A file a build left where one of the new paths puts one: cloned again
			session.LogWarn([]byte(fmt.Sprintf("Could not apply them (%s): cloning the folder again", withGitHint(err, conf))))
			if err := os.RemoveAll(sessionCommitFolder); err != nil {
				session.LogError([]byte(fmt.Sprintf("Error while deleting commit folder: %s", err.Error())))
				return "", err
			}
			return w.buildStructureCloning(session, checkout)
		}
	}
	if err := w.updateSubmodules(session, sessionCommitFolder); err != nil {
		return "", err
	}

	return sessionCommitFolder, nil
}

// updateSubmodules checks out the submodules under the paths, at the commit of the session.
// A sparse clone checks nothing out by itself, and git would clone those outside the paths
// too; without paths, the clone (--recurse-submodules) took care of them, as it always did.
func (w *SessionFilesystemWorker) updateSubmodules(session *models.Session, repoFolder string) error {
	conf := session.GetConfiguration()
	paths := session.GetPaths()
	if len(paths) == 0 || !*conf.RecurseSubmodules {
		return nil
	}
	err := w.gitClient.UpdateSubmodules(
		repoFolder,
		paths,
		versioning.WithSubmodulesDisableTerminalPrompt(*conf.DisableTerminalPrompt),
		versioning.WithSubmodulesCredentials(gitCredentials(conf)),
	)
	if err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while checking out the submodules: %s", withGitHint(err, conf))))
	}
	return err
}
