package background

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
	"github.com/wufe/polo/pkg/storage"
)

type SessionCleanWorker struct {
	sessionStorage *storage.Session
	mediator       *Mediator
	runtimes       *runtime.Registry
}

func NewSessionCleanWorker(sessionStorage *storage.Session, mediator *Mediator, runtimes *runtime.Registry) *SessionCleanWorker {
	worker := &SessionCleanWorker{
		sessionStorage: sessionStorage,
		mediator:       mediator,
		runtimes:       runtimes,
	}
	return worker
}

func (w *SessionCleanWorker) Start() {
	w.startAcceptingSessionCleanRequests()
}

func (w *SessionCleanWorker) startAcceptingSessionCleanRequests() {
	go func() {
		for {
			sessionToClean := <-w.mediator.CleanSession.Chan
			session := sessionToClean.Session

			bus := session.GetEventBus()

			killReason := session.GetKillReason()
			session.LogInfo([]byte("Cleaning up session"))
			session.SetStatus(sessionToClean.Status)
			w.sessionStorage.Update(sessionToClean.Session)
			conf := session.GetConfiguration()

			// Stopping running build for current session
			if _, cancel, ok := session.Context.TryGet(models.SessionBuildContextKey); ok {
				cancel()
			}

			sessionCleanContext, cancelSessionClean := context.WithTimeout(context.Background(), time.Second*300)
			sessionRuntime, err := w.runtimes.For(session)
			if err == nil {
				err = sessionRuntime.Clean(sessionCleanContext, session)
			} else {
				session.LogError([]byte(err.Error()))
			}
			if err != nil {
				session.LogWarn([]byte("Clean aborted"))
			}
			cancelSessionClean()

			session.LogInfo([]byte("Session cleaned up"))
			appStartupRetries := conf.Startup.Retries
			appCleanOnExit := *conf.CleanOnExit

			shouldTryCleanFolders := false
			sessionGetsRecycled := false
			sessionFailed := false

			if killReason == models.KillReasonBuildFailed || killReason == models.KillReasonHealthcheckFailed {
				maxRetries := appStartupRetries
				if maxRetries > 0 {
					retriesCount := session.GetStartupRetriesCount()
					if retriesCount < maxRetries {
						sessionGetsRecycled = true
						retriesCount++
						session.LogWarn([]byte(fmt.Sprintf("[%d/%d] Retrying session startup.", retriesCount, maxRetries)))
						bus.PublishEvent(models.SessionEventTypeBuildGettingRetried, session)
						w.mediator.BuildSession.Enqueue(session.Checkout, session.Application, session, nil, false)
					} else {
						session.LogWarn([]byte("Max startup retries exceeded."))
						shouldTryCleanFolders = true
						sessionFailed = true
					}
				} else {
					shouldTryCleanFolders = true
					sessionFailed = true
				}
			} else {
				shouldTryCleanFolders = true
			}

			if shouldTryCleanFolders {
				if appCleanOnExit {
					bus.PublishEvent(models.SessionEventTypeFolderClean, session)
					w.removeSessionFolder(session)
				}
			}

			if session.GetKillReason() == models.KillReasonStopped {
				// FEATURE: Hot swap
				// Check if the killed session should have been replaced by another session
				for _, replacement := range w.sessionStorage.GetAllAliveSessions() {
					if w.isSessionGettingReplacedBySession(session, replacement) {
						// If so, tell this session that it does not
						// replace anything anymore
						replacement.SetReplaces(nil)
						// And destroy it too
						replacement.SetKillReason(models.KillReasonStopped)
						w.mediator.DestroySession.Enqueue(replacement, nil)
						w.sessionStorage.Update(replacement)
					}
				}
			}

			// Failed sessions used to stay in the database forever, although only
			// alive ones get loaded: the failed ones stay in memory, among the failures
			w.sessionStorage.Delete(session)

			if sessionFailed {
				w.sessionStorage.AddSessionToCategory(storage.SessionCategoryFailedToStart, session)
			}

			if !sessionGetsRecycled {
				bus := session.GetEventBus()
				bus.Close()
				// Ends the terminal output: the log viewers reading it get to its end
				session.GetTTYOutput().Close()
			}

			session.Application.GetEventBus().PublishEvent(models.ApplicationEventTypeSessionCleaned, session.Application)
		}
	}()
}

// removeSessionFolder deletes the folder of a session that is done, unless another session of the
// same commit and paths still uses it: it is theirs (see folderUser)
func (w *SessionCleanWorker) removeSessionFolder(session *models.Session) {
	folder := session.Folder
	if folder == "" {
		// Its checkout failed before the folder was known: nothing to delete
		return
	}
	if other := w.folderUser(session); other != nil {
		session.LogInfo([]byte(fmt.Sprintf("Keeping session folder %s: session %s uses it", folder, other.UUID)))
		return
	}
	session.LogInfo([]byte(fmt.Sprintf("Deleting session folder %s", folder)))
	if err := removeFolder(folder); err != nil {
		session.LogError([]byte(fmt.Sprintf("Error while removing session folder: %s", err.Error())))
	}
}

// folderUser is another session of the commit of session checked out with the same paths, and so
// in its folder, that still needs it: one alive (stopped, then started again at the commit: it
// checks out the same folder), or one stopping, not cleaned yet: its clean commands run there, and
// a retry starts there again (a build that fails its health check stops, then is retried). The
// last of them to be cleaned deletes the folder
func (w *SessionCleanWorker) folderUser(session *models.Session) *models.Session {
	paths := session.GetPaths()
	for _, other := range w.sessionStorage.GetAll() {
		if other == session || other.Application != session.Application || other.CommitID != session.CommitID || !slices.Equal(other.GetPaths(), paths) {
			continue
		}
		if status := other.GetStatus(); status.IsAlive() || status == models.SessionStatusStopping {
			return other
		}
	}
	return nil
}

// removedFolderPrefix names the folders being deleted, next to the sessions' folders
const removedFolderPrefix = ".polo-removed-"

// removeFolder moves folder aside at once (a rename), then deletes it: a session of the same
// commit that starts while its files go (a node_modules takes seconds) clones a folder of its
// own, instead of taking this one half deleted, without its .git. What earlier removals left
// there (a process still writing in the folder) goes too.
func removeFolder(folder string) error {
	parent := filepath.Dir(folder)
	aside := filepath.Join(parent, fmt.Sprintf("%s%s-%d", removedFolderPrefix, filepath.Base(folder), time.Now().UnixNano()))
	if err := os.Rename(folder, aside); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		// Not moved (a file in use, on Windows): deleted where it is
		return os.RemoveAll(folder)
	}
	err := os.RemoveAll(aside)
	if entries, readErr := os.ReadDir(parent); readErr == nil {
		for _, entry := range entries {
			if name := entry.Name(); strings.HasPrefix(name, removedFolderPrefix) && filepath.Join(parent, name) != aside {
				os.RemoveAll(filepath.Join(parent, name))
			}
		}
	}
	return err
}

func (w *SessionCleanWorker) isSessionGettingReplacedBySession(replaced *models.Session, replacement *models.Session) bool {
	for _, s := range replacement.GetReplaces() {
		if s == replaced {
			return true
		}
	}
	return false
}
