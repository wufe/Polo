package background

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/versioning"
)

type ApplicationFetchWorker struct {
	sessionStorage    *storage.Session
	mediator          *Mediator
	repositoryFetcher versioning.RepositoryFetcher
	gitClient         versioning.GitClient
	log               logging.Logger
	// failed counts the fetches of each application that failed in a row, retried (fetchRetries)
	failed   map[string]int
	failedMu sync.Mutex
	// compared is the last answer of changesToBuild for each watched checkout of each
	// application: the same two commits, paths and ignored files are compared once, not at
	// every fetch
	compared   map[string]comparison
	comparedMu sync.Mutex
}

// comparison is whether two commits differ in what builds a watched branch: a file under an
// application's paths that its watch_ignore does not list
type comparison struct {
	from, to string
	paths    []string
	ignore   string
	changed  bool
}

// fetchRetries are how long a failed fetch waits before it tries again: a remote that does not
// answer for a moment (ibis swapped or restarting, or still starting behind this very Polo) is
// not an error yet. Only a fetch that fails them all is reported
var fetchRetries = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second}

// retryFetch tells whether a failed fetch of the application tries again, and in how long
func (w *ApplicationFetchWorker) retryFetch(appID string) (time.Duration, bool) {
	w.failedMu.Lock()
	defer w.failedMu.Unlock()
	attempt := w.failed[appID]
	if attempt >= len(fetchRetries) {
		delete(w.failed, appID)
		return 0, false
	}
	w.failed[appID] = attempt + 1
	return fetchRetries[attempt], true
}

func (w *ApplicationFetchWorker) fetched(appID string) {
	w.failedMu.Lock()
	defer w.failedMu.Unlock()
	delete(w.failed, appID)
}

func NewApplicationFetchWorker(sessionStorage *storage.Session, repositoryFetcher versioning.RepositoryFetcher, gitClient versioning.GitClient, mediator *Mediator, log logging.Logger) *ApplicationFetchWorker {
	worker := &ApplicationFetchWorker{
		sessionStorage:    sessionStorage,
		repositoryFetcher: repositoryFetcher,
		gitClient:         gitClient,
		mediator:          mediator,
		log:               log,
		failed:            map[string]int{},
	}
	return worker
}

func (w *ApplicationFetchWorker) Start() {
	w.startAcceptingFetchRequests()
}

func (w *ApplicationFetchWorker) startAcceptingFetchRequests() {
	go func() {
		for {
			applicationFetchReq := <-w.mediator.ApplicationFetch.RequestChan
			w.FetchApplicationRemote(applicationFetchReq.Application, applicationFetchReq.WatchObjects)
			w.mediator.ApplicationFetch.ResponseChan <- nil
		}
	}()
}

func (w *ApplicationFetchWorker) FetchApplicationRemote(application *models.Application, watchObjects bool) {

	// TODO: Handle all these errors

	// Gone from Polo (a sub-application whose folder is gone)
	if application.IsRemoved() {
		return
	}
	bus := application.GetEventBus()
	bus.PublishEvent(models.ApplicationEventTypeFetchStarted, application)
	defer bus.PublishEvent(models.ApplicationEventTypeFetchCompleted, application)

	var baseFolder string

	application.WithRLock(func(a *models.Application) {
		baseFolder = a.BaseFolder
	})

	conf := application.GetConfiguration()
	appName := conf.Name
	appID := conf.ID
	disableTerminalPrompt := *conf.DisableTerminalPrompt
	credentials := gitCredentials(conf)

	// The configuration's paths, changed since the clone (or added to an application cloned
	// whole): applied before the fetch, which then leaves out what the clone no longer needs
	if baseFolder != "" {
		if err := w.gitClient.Sparse(
			baseFolder,
			conf.Paths,
			versioning.WithSparsePartial(partialClone(conf.Remote, conf.Paths)),
			versioning.WithSparseDisableTerminalPrompt(disableTerminalPrompt),
			versioning.WithSparseCredentials(credentials),
		); err != nil {
			w.log.Warnf("[APP:%s] Applying the paths to %s: %s", appName, baseFolder, err)
		}
	}

	fetchResult, errors := w.repositoryFetcher.Fetch(
		baseFolder,
		versioning.WithFetchAllDisableTerminalPrompt(disableTerminalPrompt),
		versioning.WithFetchAllCredentials(credentials),
	)
	if len(errors) > 0 {
		if delay, retry := w.retryFetch(appID); retry {
			w.log.Debugf("[APP:%s] Fetch failed, trying again in %s: %s", appName, delay, firstLine(errors[0].Error.Error()))
			time.AfterFunc(delay, func() { w.mediator.ApplicationFetch.Enqueue(application, watchObjects) })
			return
		}
		for _, err := range errors {
			w.log.Errorf("Error while loading application: %s", err.Error.Error())
			w.defaultApplicationErrorLog(appName, err.Error)
			if err.Critical {
				application.AddNotification(
					models.ApplicationNotificationTypeGitFetch,
					withGitHint(err.Error, conf),
					models.ApplicationNotificationLevelCritical,
					true,
				)
			}
		}
	} else {
		w.fetched(appID)
		application.RemoveNotificationByType(models.ApplicationNotificationTypeGitFetch)
	}

	// Something gone terribly wrong
	if fetchResult == nil {
		return
	}

	var lastCommitsCount int
	newCommitsCount := len(fetchResult.AppCommits)
	application.WithLock(func(a *models.Application) {
		lastCommitsCount = len(a.Commits)

		a.ObjectsToHashMap = fetchResult.ObjectsToHashMap
		a.HashToObjectsMap = fetchResult.HashToObjectsMap
		a.BranchesMap = fetchResult.BranchesMap
		a.TagsMap = fetchResult.TagsMap
		a.Commits = fetchResult.AppCommits
		a.CommitMap = fetchResult.CommitMap
		a.CommitResolver = func(id string) (*object.Commit, error) {
			return w.repositoryFetcher.Commit(baseFolder, id)
		}
	})
	application.SetFetchedAt(time.Now())

	if newCommitsCount > lastCommitsCount {
		w.log.Infof("[APP:%s] Found %d new commits", appName, newCommitsCount-lastCommitsCount)
	}

	if !watchObjects {
		return
	}

	aliveRefs := []string{}
	for _, s := range w.sessionStorage.GetAllAliveApplicationSessions(appID) {
		s.RLock()
		ref := s.Checkout
		s.RUnlock()
		aliveRefs = append(aliveRefs, ref)
	}

	watchResults := make(map[string]string)
	watchedHashes := make(map[string]bool)
	branches := conf.Branches

	aliveContains := func(ref string) bool {
		for _, r := range aliveRefs {
			if r == ref {
				return true
			}
		}
		return false
	}

	for refName, hash := range fetchResult.ObjectsToHashMap {
		if branches.BranchIsBeingWatched(refName, w.log) || aliveContains(refName) {
			if _, exists := watchedHashes[hash]; !exists {
				watchedHashes[hash] = true
				watchResults[refName] = hash
			}
		}
	}

	for checkout, hash := range watchResults {
		// The last session of the checkout, alive or not: a stopped or failed one
		// gets rebuilt only when a new commit arrives
		lastSession := w.sessionStorage.GetLastByCheckout(appName, checkout)
		buildSession := requestSessionBuilder(application, checkout)
		if lastSession != nil {
			sessionCommitID := lastSession.CommitID
			// A watched branch whose session was checked out with other paths than the
			// configuration's now is built again, new commit or not: a folder added to the paths
			// (one its build failed without) is not waited for until a commit touches it. Once:
			// the new session has the new paths, built or not
			newPaths := branches.BranchIsBeingWatched(checkout, w.log) && !slices.Equal(lastSession.GetPaths(), conf.Paths)
			if sessionCommitID != hash || newPaths {
				if !newPaths {
					// The watch_ignore of the polo.yaml the session was built from, else the
					// application's: a change of the file builds, so it is the head's too
					ignore := versioning.WatchIgnore{
						Patterns: lastSession.WatchIgnore(),
						Keep:     application.ConfigurationFor(checkout).RepositoryManifests(),
					}
					changed, known := w.changesToBuild(appID+"\x00"+checkout, baseFolder, conf.Paths, ignore, sessionCommitID, hash)
					if !changed {
						// Said once for each new head, then at debug at every fetch
						logf := w.log.Infof
						if known {
							logf = w.log.Debugf
						}
						logf("[APP:%s][WATCH] %s is at %s: %s since %s, which its session was built from: not built again", appName, checkout, hash, nothingToBuild(conf.Paths, ignore.Patterns), sessionCommitID)
						continue
					}
				}
				if newPaths {
					w.log.Infof("[APP:%s][WATCH] The paths changed since the session of %s was built: building it again", appName, checkout)
				} else {
					w.log.Infof("[APP:%s][WATCH] Detected new commit on %s", appName, checkout)
				}
				// FEATURE: Hot swap
				// Set the previous' session kill-reason to "replaced"
				// and create a new session.
				// This new one will be aware that it is a replacement for another session that is going to expire.
				// When the new one gets started, the old one gets destroyed.
				bus.PublishEvent(models.ApplicationEventTypeHotSwap, application, lastSession)
				buildSession(w.mediator, nil, w.sessionStorage.GetReplaceableApplicationSessions(appID, checkout))
			}
		} else {
			w.log.Infof("[APP:%s][WATCH] Auto-start on %s", appName, checkout)
			bus.PublishEvent(models.ApplicationEventTypeAutoStart, application)
			buildSession(w.mediator, nil, w.sessionStorage.GetReplaceableApplicationSessions(appID, checkout))
		}
	}
}

// changesToBuild tells whether the head of a watched branch changes, since the commit its last
// session was built from, a file in the checkout of the application's paths that its
// watch_ignore does not list (versioning.ChangesToBuild; the repository's polo.yaml always
// builds): several commits may have arrived with one fetch. Without paths and watch_ignore, or when the two commits cannot be compared (the
// session's is gone, after a force push), it does: the branch is built.
// The answer for a checkout (key: the application and the checkout) is kept, and known says it
// was: a head that moved outside the paths, or changed only ignored files, stays ahead of the
// session until a commit changes more, and comparing the two trees reads tens of objects of the
// clone, which would be done again at every fetch.
func (w *ApplicationFetchWorker) changesToBuild(key string, baseFolder string, paths []string, ignore versioning.WatchIgnore, from string, to string) (changed bool, known bool) {
	if len(paths) == 0 && len(ignore.Patterns) == 0 {
		return true, false
	}
	w.comparedMu.Lock()
	last, found := w.compared[key]
	w.comparedMu.Unlock()
	if found && last.from == from && last.to == to && slices.Equal(last.paths, paths) && last.ignore == ignore.Key() {
		return last.changed, true
	}
	files, err := w.repositoryFetcher.ChangedFiles(baseFolder, from, to)
	if err != nil {
		w.log.Debugf("Comparing %s with %s: %s", from, to, err)
		return true, false
	}
	changed = versioning.ChangesToBuild(files, paths, ignore.Files())
	w.comparedMu.Lock()
	if w.compared == nil {
		w.compared = map[string]comparison{}
	}
	w.compared[key] = comparison{from: from, to: to, paths: slices.Clone(paths), ignore: ignore.Key(), changed: changed}
	w.comparedMu.Unlock()
	return changed, false
}

// nothingToBuild says why the changes of a watched branch don't build it again
func nothingToBuild(paths []string, ignore []string) string {
	switch {
	case len(ignore) == 0:
		return "nothing changed under paths"
	case len(paths) == 0:
		return "only files watch_ignore lists changed"
	default:
		return "nothing changed under paths but files watch_ignore lists"
	}
}

func requestSessionBuilder(a *models.Application, ref string) func(*Mediator, *models.Session, []*models.Session) {
	return func(mediator *Mediator, previousSession *models.Session, sessionsToBeReplaced []*models.Session) {
		mediator.BuildSession.Enqueue(ref, a, previousSession, sessionsToBeReplaced, false)
	}
}

func (w *ApplicationFetchWorker) defaultApplicationErrorLog(name string, err error, except ...error) {
	if err != nil {
		var foundError error
		for _, exceptErr := range except {
			if exceptErr == err {
				foundError = exceptErr
			}
		}
		if foundError == nil {
			w.log.Errorf("[APP:%s] %s", name, err.Error())
		}
	}
}

// firstLine is the first line of a message (git's errors run over several)
func firstLine(message string) string {
	line, _, _ := strings.Cut(message, "\n")
	return line
}
