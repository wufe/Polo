package background

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kennygrant/sanitize"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/versioning"
)

// An application Polo could not clone gets cloned again, sooner at first: a git host
// down or a key not mounted yet when Polo starts (in a pod, for one) must not leave the
// application loading until Polo restarts
const (
	cloneRetryFirst = 2 * time.Second
	cloneRetryMax   = time.Minute
)

type ApplicationInitWorker struct {
	global    *models.GlobalConfiguration
	gitClient versioning.GitClient
	mediator  *Mediator
	log       logging.Logger
	// retries holds the last wait before cloning each application again
	retries   map[*models.Application]time.Duration
	retriesMu sync.Mutex
	// sessionsLoaded is closed by SessionsLoaded (WatchAtStart): each application then fetches
	// its watched branches as soon as it is ready
	sessionsLoaded     chan struct{}
	sessionsLoadedOnce sync.Once
}

// WatchAtStart makes every application start (or update) its watched branches as soon as it is
// ready and the sessions of the last run are back (SessionsLoaded), instead of one
// fetch.interval after Polo started: until then nothing served the main branch. Call it before
// the applications get initialized.
func (w *ApplicationInitWorker) WatchAtStart() {
	w.sessionsLoaded = make(chan struct{})
}

// SessionsLoaded tells that the sessions of the last run are back: watching the branches can
// no longer start a session next to one that is being resumed
func (w *ApplicationInitWorker) SessionsLoaded() {
	if w.sessionsLoaded != nil {
		w.sessionsLoadedOnce.Do(func() { close(w.sessionsLoaded) })
	}
}

func NewApplicationInitWorker(globalConfiguration *models.GlobalConfiguration, gitClient versioning.GitClient, mediator *Mediator, logger logging.Logger) *ApplicationInitWorker {
	worker := &ApplicationInitWorker{
		global:    globalConfiguration,
		gitClient: gitClient,
		mediator:  mediator,
		log:       logger,
		retries:   map[*models.Application]time.Duration{},
	}
	return worker
}

func (w *ApplicationInitWorker) Start() {
	w.startAcceptingInitRequests()
}

func (w *ApplicationInitWorker) startAcceptingInitRequests() {
	go func() {
		for {
			application := <-w.mediator.ApplicationInit.RequestChan
			err := w.InitApplication(application)
			w.mediator.ApplicationInit.ResponseChan <- err
		}
	}()
}

func (w *ApplicationInitWorker) InitApplication(application *models.Application) error {
	bus := application.GetEventBus()
	bus.PublishEvent(models.ApplicationEventTypeInitializationStarted, application)
	conf := application.GetConfiguration()
	name := conf.Name
	remote := conf.Remote
	disableTerminalPrompt := *conf.DisableTerminalPrompt
	recurseSubmodules := *conf.RecurseSubmodules

	w.log.Infof("[APP:%s] Initializing", name)
	sessionsFolder, err := filepath.Abs(w.global.SessionsFolder)
	if err != nil {
		return err
	}
	if _, err := os.Stat(sessionsFolder); os.IsNotExist(err) { // Session folder does not exist
		err := os.Mkdir(sessionsFolder, 0755)
		if err != nil {
			return err
		}
	}
	applicationName := sanitize.Name(name)
	applicationFolder := filepath.Join(sessionsFolder, applicationName)
	if _, err := os.Stat(applicationFolder); os.IsNotExist(err) { // Application folder does not exist
		err := os.Mkdir(applicationFolder, 0755)
		if err != nil {
			return err
		}
	}
	application.SetFolder(applicationFolder)

	baseFolder := filepath.Join(applicationFolder, "_base") // Folder used for performing periodic git fetch --all and/or git log
	if _, err := os.Stat(baseFolder); os.IsNotExist(err) {  // Application folder does not exist

		err = w.gitClient.Clone(
			applicationFolder,
			"_base",
			remote,
			versioning.WithCloneDisableTerminalPrompt(disableTerminalPrompt),
			versioning.WithCloneRecurseSubmodules(recurseSubmodules),
			versioning.WithCloneCredentials(gitCredentials(conf)),
			// With paths, commits and trees only: the graph and the watch read nothing else
			versioning.WithCloneSparse(conf.Paths, partialClone(conf.Remote, conf.Paths)),
		)
		if err != nil {

			additionalErrorInstructions := ""
			if disableTerminalPrompt {
				additionalErrorInstructions = "\nIf it's not working only on Polo, try to set `disable_terminal_prompt: false` after the `remote` url, in configuration"
			}

			application.AddNotification(
				models.ApplicationNotificationTypeGitClone,
				fmt.Sprintf("%s\n\nEnsure your git cli can do a `clone`: Polo tries again by itself, every minute at most%s", withGitHint(err, conf), additionalErrorInstructions),
				models.ApplicationNotificationLevelCritical,
				true,
			)
			// A clone that failed half way must not pass for a repository next time
			os.RemoveAll(baseFolder)
			w.cloneAgainLater(application, err)
			return err
		}

	}
	w.retriesMu.Lock()
	delete(w.retries, application)
	w.retriesMu.Unlock()
	application.RemoveNotificationByType(models.ApplicationNotificationTypeGitClone)
	application.SetBaseFolder(baseFolder)

	w.mediator.ApplicationFetch.Enqueue(application, false)
	w.startApplicationFetchRoutine(application)

	application.SetStatus(models.ApplicationStatusReady)

	bus.PublishEvent(models.ApplicationEventTypeInitializationCompleted, application)

	return nil
}

// cloneAgainLater initializes the application again after a wait twice as long as the last one
func (w *ApplicationInitWorker) cloneAgainLater(application *models.Application, err error) {
	w.retriesMu.Lock()
	wait := min(max(w.retries[application]*2, cloneRetryFirst), cloneRetryMax)
	w.retries[application] = wait
	w.retriesMu.Unlock()
	name := application.GetConfiguration().Name
	w.log.Warnf("[APP:%s] The clone failed, trying again in %s: %s", name, wait, err)
	time.AfterFunc(wait, func() {
		// Its failure is logged, and scheduled again, by InitApplication
		if !application.IsRemoved() {
			w.mediator.ApplicationInit.Enqueue(application)
		}
	})
}

func (w *ApplicationInitWorker) startApplicationFetchRoutine(application *models.Application) {
	go func() {
		if w.sessionsLoaded != nil {
			<-w.sessionsLoaded
			w.mediator.ApplicationFetch.Enqueue(application, true)
		}
		for {
			// Obtaining fetchInterval here because the configuration might change
			conf := application.GetConfiguration()
			fetchInterval := conf.Fetch.Interval
			time.Sleep(time.Duration(fetchInterval) * time.Second)
			// Gone from Polo (a sub-application whose folder is gone)
			if application.IsRemoved() {
				return
			}

			w.mediator.ApplicationFetch.Enqueue(application, true)
		}
	}()
}

func appendWithoutDup(slice []string, elem ...string) []string {
	for _, currentElem := range elem {
		foundIndex := -1
		for i, sliceElem := range slice {
			if sliceElem == currentElem {
				foundIndex = i
			}
		}
		if foundIndex == -1 {
			slice = append(slice, currentElem)
		}
	}
	return slice
}
