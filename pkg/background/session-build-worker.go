package background

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/http/net"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
	"github.com/wufe/polo/pkg/storage"
)

var (
	ErrWrongSessionState error = runtime.ErrWrongSessionState
	ErrCommandFailed     error = errors.New("Command failed")
	// errHeld stops a start right before it serves: it waits for a confirmation
	errHeld = errors.New("waiting for a confirmation")
)

// heldPoll is how often the held sessions are looked at: one left with nothing alive to
// replace (the running session stopped, failed or was deleted) starts by itself
var heldPoll = 2 * time.Second

type SessionBuildWorker struct {
	// limit is global.max_concurrent_sessions, as Polo applies it now (it reads the files again)
	limit              *models.SessionsLimit
	applicationStorage *storage.Application
	sessionStorage     *storage.Session
	mediator           *Mediator
	sessionBuilder     *models.SessionBuilder
	log                logging.Logger
	runtimes           *runtime.Registry
	portRetriever      net.PortRetriever
}

func NewSessionBuildWorker(
	limit *models.SessionsLimit,
	applicationStorage *storage.Application,
	sessionStorage *storage.Session,
	mediator *Mediator,
	sessionBuilder *models.SessionBuilder,
	log logging.Logger,
	runtimes *runtime.Registry,
	portRetriever net.PortRetriever,
) *SessionBuildWorker {
	worker := &SessionBuildWorker{
		limit:              limit,
		applicationStorage: applicationStorage,
		sessionStorage:     sessionStorage,
		mediator:           mediator,
		sessionBuilder:     sessionBuilder,
		log:                log,
		runtimes:           runtimes,
		portRetriever:      portRetriever,
	}
	return worker
}

func (w *SessionBuildWorker) Start() {
	w.startAcceptingNewSessionRequests()
	w.startAcceptingConfirmations()
	w.watchHeldSessions()
}

// startAcceptingConfirmations starts the held sessions a builder switched to
func (w *SessionBuildWorker) startAcceptingConfirmations() {
	go func() {
		for session := range w.mediator.ConfirmSession.Chan {
			session.LogInfo([]byte("Switching to this session: confirmed"))
			go w.serveHeld(session)
		}
	}()
}

// watchHeldSessions starts the held sessions that have nothing alive left to replace: a
// confirmation would stop nothing
func (w *SessionBuildWorker) watchHeldSessions() {
	go func() {
		ticker := time.NewTicker(heldPoll)
		defer ticker.Stop()
		for range ticker.C {
			for _, session := range w.sessionStorage.GetAllAliveSessions() {
				if !session.IsHeld() || anyAlive(session.GetReplaces()) {
					continue
				}
				session.LogInfo([]byte("The session it waited to replace is gone: starting"))
				go w.serveHeld(session)
			}
		}
	}()
}

func anyAlive(sessions []*models.Session) bool {
	for _, s := range sessions {
		if s.IsAlive() {
			return true
		}
	}
	return false
}

// serveHeld starts a held session: it stops the sessions it replaces, then runs its commands
// from the one serving it (the ones before ran already). A session confirmed twice starts once.
func (w *SessionBuildWorker) serveHeld(session *models.Session) {
	if !session.Unhold() {
		return
	}
	w.sessionStorage.Update(session)
	session.GetEventBus().PublishEvent(models.SessionEventTypeConfirmed, session)
	w.startSession(session, true)
}

func (w *SessionBuildWorker) startAcceptingNewSessionRequests() {
	go func() {
		for {
			// I'm trying to build my session.
			// Wait here until someone requests some work
			sessionBuildRequest := <-w.mediator.BuildSession.RequestChan

			sessionBuildResult := w.acceptSessionBuild(sessionBuildRequest)

			w.mediator.BuildSession.ResponseChan <- sessionBuildResult
		}
	}()
}

func (w *SessionBuildWorker) RequestNewSession(buildInput *queues.SessionBuildInput) *queues.SessionBuildResult {
	return w.mediator.BuildSession.Enqueue(buildInput.Checkout, buildInput.Application, buildInput.PreviousSession, buildInput.SessionsToBeReplaced, buildInput.DetectBranchOrTag)
}

func (w *SessionBuildWorker) acceptSessionBuild(input *queues.SessionBuildInput) (result *queues.SessionBuildResult) {

	defer func() {
		if err := recover(); err != nil {
			w.log.Errorf("Session build request for %s failed: %v", input.Checkout, err)
			result = &queues.SessionBuildResult{
				Result:        queues.SessionBuildResultFailed,
				FailingReason: fmt.Errorf("uncaught error: %v", err).Error(),
			}
		}
	}()

	appBus := input.Application.GetEventBus()

	conf := input.Application.GetConfiguration()
	appMaxConcurrentSessions := conf.MaxConcurrentSessions

	var basedOnPreviousSession bool
	var recyclingPreviousSession bool

	if input.PreviousSession != nil {
		basedOnPreviousSession = true
		killReason := input.PreviousSession.GetKillReason()
		switch killReason {
		case models.KillReasonBuildFailed, models.KillReasonHealthcheckFailed:
			recyclingPreviousSession = true
		default:
		}
	}

	// A branch, a tag, or a commit ID (looked up in the repository when no ref points to it)
	commitID, foundCommit, commitFound := input.Application.LookupCheckout(input.Checkout)

	if !basedOnPreviousSession && commitFound {
		// Check if someone else just requested the same type of session
		// looking through all open session and comparing applications and checkouts.
		// Done before the limits: at the limit, asking for a session that already
		// exists used to fail
		// With the paths it would be checked out with: after they changed, the session of the
		// same commit checked out with the old ones is built again (see the watch)
		sessionAlreadyBeingBuilt := w.sessionStorage.GetAliveApplicationSessionByCommitIDAndPaths(
			commitID,
			input.Application,
			input.Application.GetConfiguration().Paths,
		)
		if sessionAlreadyBeingBuilt != nil {
			// Not in the session logs: forward links ask for their session on every request
			w.log.Tracef("Another session with the UUID %s has already being requested for checkout %s", sessionAlreadyBeingBuilt.UUID, input.Checkout)
			return &queues.SessionBuildResult{
				Result:  queues.SessionBuildResultAlreadyBuilt,
				Session: sessionAlreadyBeingBuilt,
			}
		}
	}

	// A session asked for (the manager, the API, a link) of a checkout whose sessions cannot run
	// next to another (recycle.replace: stop_first, confirm) replaces them, as the watch's does:
	// the old one of a branch stops right before the new one serves (confirm: once a builder
	// switches). With overlap it starts next to them, as it always did
	replaced := input.SessionsToBeReplaced
	if !basedOnPreviousSession && len(replaced) == 0 && commitFound &&
		input.Application.ConfigurationFor(input.Checkout).Recycle.StopsFirst() {
		replaced = w.sessionStorage.GetReplaceableApplicationSessions(conf.ID, input.Checkout)
	}

	// The sessions this one replaces stop before it serves (recycle.replace: stop_first):
	// they don't count, or a single session (max_concurrent_sessions: 1) could never be replaced
	stopping := stoppingFirst(replaced)
	aliveCount := len(w.sessionStorage.GetAllAliveSessions()) - stopping
	if aliveCount >= w.limit.Get() {
		return &queues.SessionBuildResult{
			Result:        queues.SessionBuildResultFailed,
			FailingReason: "Reached global maximum concurrent sessions",
		}
	}

	if w.sessionStorage.AliveByApplicationCount(input.Application)-stopping >= appMaxConcurrentSessions {
		return &queues.SessionBuildResult{
			Result:        queues.SessionBuildResultFailed,
			FailingReason: "Reached maximum concurrent sessions for this application",
		}
	}

	var session *models.Session
	if recyclingPreviousSession {
		session = w.sessionBuilder.Build(input.PreviousSession)
		session.ResetVariables()
		// Its metrics are those of the attempt that starts (the build page reads them)
		session.ResetMetrics()
		session.IncStartupRetriesCount()
	} else {
		sessionUUID := uuid.NewString()
		session = w.sessionBuilder.Build(&models.Session{
			UUID:        sessionUUID,
			Port:        0,
			Status:      models.SessionStatusStarting,
			Application: input.Application,
			CommitID:    input.Checkout, // Commit ID
			Checkout:    input.Checkout, // The branch name or the commit ID
			DisplayName: input.Checkout, // The branch name or the alias
		})
	}

	// Build new alias, unless the session is being retried:
	// links shared during the first attempt keep working
	if !recyclingPreviousSession || session.Alias == "" {
		sessionsNames := w.sessionStorage.GetAllSessionsNames()
		session.Alias = models.NewSessionAlias(sessionsNames)
	}

	appBus.PublishEvent(models.ApplicationEventTypeSessionBuild, input.Application, session)

	if len(replaced) > 0 {
		session.SetReplaces(replaced)
	}

	// Getting configuration matching this session
	conf = session.GetConfiguration()
	appPort := conf.Port
	// What it is checked out with: from now, whatever the configuration becomes (a retry
	// takes the configuration's again)
	session.SetPaths(conf.Paths)

	if !commitFound {
		return &queues.SessionBuildResult{
			Result:        queues.SessionBuildResultFailed,
			FailingReason: fmt.Sprintf("Could not find the hash of the selected checkout %s", input.Checkout),
		}
	}

	session.LogInfo([]byte(fmt.Sprintf("Creating session %s", session.UUID)))

	freePort, err := w.portRetriever.GetFreePort(appPort)
	if err != nil {
		w.log.Errorln("Could not get a free port", err)
		return &queues.SessionBuildResult{
			Result:        queues.SessionBuildResultFailed,
			FailingReason: "Could not get a free port",
		}
	}
	session.Port = freePort
	session.LogInfo([]byte(fmt.Sprintf("Found new free port: %d", session.Port)))

	session.CommitID = commitID

	commit := foundCommit

	if commit == nil {
		return &queues.SessionBuildResult{
			Result:        queues.SessionBuildResultFailed,
			FailingReason: "Commit not available",
		}
	}

	session.Commit = models.DetachCommit(commit)
	session.LogInfo([]byte(fmt.Sprintf("Requested checkout to %s (%s)", input.Checkout, session.CommitID)))

	// Set display-name based on checkout being a commit ID or not
	// If input.detectBranchOrTag is set to true, the session's display name
	// will be set with the name of the branch or the name of the tag,
	// if given checkout name corresponds to a commitID
	_, checkoutIsTag := input.Application.TagsMap[input.Checkout]
	_, checkoutIsBranch := input.Application.BranchesMap[input.Checkout]
	object, checkoutIsObject := input.Application.HashToObjectsMap[input.Checkout]
	if input.DetectBranchOrTag && checkoutIsObject {
		// input.checkout is a commitID
		// corresponding to a branch or a tag
		if len(object.Branches) > 0 {
			session.DisplayName = object.Branches[0]
		} else if len(object.Tags) > 0 {
			session.DisplayName = object.Tags[0]
		}
	} else if !checkoutIsTag && !checkoutIsBranch {
		session.DisplayName = session.Alias
	} else {
		session.DisplayName = input.Checkout
	}

	session.SetVariable("uuid", session.UUID)
	session.SetVariable("name", session.Alias)
	session.SetVariable("port", fmt.Sprint(session.Port))
	session.SetVariable("commit", session.CommitID)

	// After the variables: the target used to be logged as http://127.0.0.1:{{port}}.
	// A runtime may fill in the rest later (kubernetes: the namespace) and log it then.
	if target := session.GetTarget(); !strings.Contains(target, "{{") {
		session.LogInfo([]byte(fmt.Sprintf("Session target is %s", target)))
	}

	w.sessionStorage.Add(session)

	go w.buildSession(session)

	result = &queues.SessionBuildResult{
		Result:   queues.SessionBuildResultSucceeded,
		Session:  session,
		EventBus: session.GetEventBus(),
	}

	return result
}

func (w *SessionBuildWorker) buildSession(session *models.Session) {
	session.GetEventBus().PublishEvent(models.SessionEventTypeBuildStarted, session)
	w.startSession(session, false)
}

// startSession builds a session and starts it; resumed starts a held session once confirmed:
// its folder is ready and its commands ran up to the one serving it
func (w *SessionBuildWorker) startSession(session *models.Session, resumed bool) {
	// The start may last startup.timeout from now: the timeout is known once the folder is
	// checked out (the polo.yaml of the repository may say it)
	started := time.Now()
	sessionBuildContext, cancelSessionStart := context.WithCancel(context.Background())
	defer session.Context.
		Named(models.SessionBuildContextKey).
		With(sessionBuildContext, cancelSessionStart).
		Delete()
	defer cancelSessionStart()

	done := make(chan struct{})
	quit := make(chan struct{})
	confirm := func() {
		close(done)
	}
	abort := func() {
		session.Application.GetEventBus().PublishEvent(models.ApplicationEventTypeSessionBuildFailed, session.Application)
		close(quit)
	}

	calcBuildMetrics := func() {}
	if !resumed {
		calcBuildMetrics = models.NewMetricsForSession(session)("Build (total)")
		session.GetEventBus().PublishEvent(models.SessionEventTypePreparingFolders, session)
		err := w.prepareFolders(session)
		if err != nil {
			session.LogError([]byte(fmt.Sprintf("Could not build session commit structure: %s", err.Error())))
			session.SetKillReason(models.KillReasonBuildFailed)
			session.GetEventBus().PublishEvent(models.SessionEventTypePreparingFoldersFailed, session)
			abort()
			w.mediator.CleanSession.Enqueue(session, models.SessionStatusStartFailed)
			return
		}
		if err := w.takeRepositoryConfiguration(session); err != nil {
			// A file the repository holds but Polo cannot take: never the application's commands instead
			session.LogError([]byte(err.Error()))
			session.SetKillReason(models.KillReasonBuildFailed)
			session.GetEventBus().PublishEvent(models.SessionEventTypePreparingFoldersFailed, session)
			abort()
			w.mediator.CleanSession.Enqueue(session, models.SessionStatusStartFailed)
			return
		}
		w.sessionStorage.Update(session)
	}
	conf := session.GetConfiguration()
	appHealthcheck := conf.Healthcheck
	sessionStartContext, cancelSessionStartTimeout := context.WithDeadline(sessionBuildContext, started.Add(time.Second*time.Duration(conf.Startup.Timeout)))
	defer cancelSessionStartTimeout()

	// Cleanup on context done
	go func() {
		for {
			select {
			case <-quit:
				session.LogError([]byte("Execution aborted"))
				if session.GetKillReason() == models.KillReasonNone {
					session.SetKillReason(models.KillReasonBuildFailed)
				}
				w.mediator.CleanSession.Enqueue(session, models.SessionStatusStartFailed)
				return
			case <-done:
				return
			}
		}
	}()
	healthcheckingStarted, err := w.execCommands(sessionStartContext, session, conf, resumed)
	if errors.Is(err, errHeld) {
		// Built: it waits, with nothing running, for a builder to switch to it
		calcBuildMetrics()
		w.sessionStorage.Update(session)
		session.GetEventBus().PublishEvent(models.SessionEventTypeHeld, session)
		confirm()
		return
	}
	if err != nil {
		if err == ErrWrongSessionState {
			if session.GetKillReason() == models.KillReasonNone {
				session.SetKillReason(models.KillReasonStopped)
			} else {
				session.LogTrace([]byte("Commands: it has been killed by the user, right?"))
			}
		}
		session.LogError([]byte(err.Error()))
		session.GetEventBus().PublishEvent(models.SessionEventTypeCommandsExecutionFailed, session)
		abort()
		return
	}

	warmup := conf.Warmup
	if len(warmup.URLs) > 0 {
		session.GetEventBus().PublishEvent(models.SessionEventTypeWarmupStarted, session)
		err := w.execWarmups(sessionStartContext, session, conf)
		if err != nil {
			if err == ErrWrongSessionState {
				if session.GetKillReason() == models.KillReasonNone {
					session.SetKillReason(models.KillReasonStopped)
				} else {
					session.LogTrace([]byte("Warmup: it has been killed by the user, right?"))
				}
			}
			session.LogError([]byte(err.Error()))
			session.GetEventBus().PublishEvent(models.SessionEventTypeWarmupFailed, session)
			abort()
			return
		}
	}

	calcBuildMetrics()
	w.sessionStorage.Update(session)

	if !appHealthcheck.IsEnabled() {
		if session.Status != models.SessionStatusStarted {
			w.mediator.StartSession.Enqueue(queues.SessionStartInput{
				Session: session,
			})
		}
		session.LogInfo([]byte("Session started"))
	} else {
		if !healthcheckingStarted {
			w.mediator.HealthcheckSession.Enqueue(queues.SessionHealthcheckInput{
				Session: session,
			})
			healthcheckingStarted = true
		}
	}

	session.Application.GetEventBus().PublishEvent(models.ApplicationEventTypeSessionBuildSucceeded, session.Application)
	confirm()
}

// takeRepositoryConfiguration reads the polo.yaml of the application's folder in the session's
// checkout (the first of its paths, else the root), which takes priority over the application's
// options; unless the configuration leaves it out (repository_configuration: false). A file Polo
// cannot take is an error: the application's commands are for the commits without one
func (w *SessionBuildWorker) takeRepositoryConfiguration(session *models.Session) error {
	// A retry reads it again: the file of the attempt before does not count
	session.SetRepository(nil)
	conf := session.GetConfiguration()
	if !conf.UsesRepositoryConfiguration() {
		return nil
	}
	// The first of the paths as written (the session's own are sorted), from the configuration
	// its paths were set from in this build
	folder := conf.RepositoryPath
	var file *models.RepositoryFile
	for _, name := range models.RepositoryFileNames {
		inRepository := path.Join(folder, name)
		content, err := os.ReadFile(filepath.Join(session.Folder, filepath.FromSlash(inRepository)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("Could not read %s of the repository: %s", inRepository, err.Error())
		}
		if file != nil {
			session.LogWarn([]byte(fmt.Sprintf("%s is left out: %s comes first", inRepository, file.Path)))
			continue
		}
		file = &models.RepositoryFile{Path: inRepository, Content: string(content)}
	}
	if file == nil {
		return nil
	}
	_, warnings, err := file.Parse()
	if errors.Is(err, models.ErrServerConfiguration) {
		session.LogWarn([]byte(fmt.Sprintf("%s of the repository: %s", file.Path, err.Error())))
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s of the repository cannot be taken: %s", file.Path, err.Error())
	}
	for _, warning := range warnings {
		session.LogWarn([]byte(fmt.Sprintf("%s of the repository: %s", file.Path, warning)))
	}
	session.SetRepository(file)
	session.LogInfo([]byte(fmt.Sprintf("Taking %s of the repository: what it says comes before the application's options", file.Path)))
	conf = session.GetConfiguration()
	// The port was chosen before the file was read
	if slices.Contains(conf.Port.Except, session.Port) {
		port, err := w.portRetriever.GetFreePort(conf.Port)
		if err != nil {
			return fmt.Errorf("Could not get a free port outside the port.except of %s", file.Path)
		}
		session.SetPort(port)
		session.LogInfo([]byte(fmt.Sprintf("Found new free port: %d (%s leaves out the one before)", port, file.Path)))
	}
	if target := session.GetTarget(); !strings.Contains(target, "{{") {
		session.LogInfo([]byte(fmt.Sprintf("Session target is %s", target)))
	}
	return nil
}

func (w *SessionBuildWorker) prepareFolders(session *models.Session) error {
	calcFolderPrepareMetrics := models.NewMetricsForSession(session)("Prepare folder")
	defer calcFolderPrepareMetrics()
	fsResponse := w.mediator.SessionFileSystem.Enqueue(session)
	workingDir := fsResponse.CommitFolder
	err := fsResponse.Err
	session.Folder = workingDir
	return err
}

func (w *SessionBuildWorker) execCommands(ctx context.Context, session *models.Session, conf models.ApplicationConfiguration, resumed bool) (healthcheckingStarted bool, err error) {
	session.GetEventBus().PublishEvent(models.SessionEventTypeCommandsExecutionStarted, session)
	metric := "Startup commands"
	if resumed {
		metric = "Startup commands (after the switch)"
	}
	calcCommandMetrics := models.NewMetricsForSession(session)(metric)
	defer calcCommandMetrics()

	sessionRuntime, err := w.runtimes.For(session)
	if err != nil {
		return false, err
	}
	err = sessionRuntime.Start(ctx, session, runtime.StartHooks{
		StepDone: func() {
			w.sessionStorage.Update(session)
		},
		StartHealthchecking: func() {
			if !healthcheckingStarted && conf.Healthcheck.IsEnabled() {
				w.mediator.HealthcheckSession.Enqueue(queues.SessionHealthcheckInput{
					Session: session,
				})
				healthcheckingStarted = true
			}
		},
		BeforeServing: func() error {
			if !conf.Recycle.StopsFirst() {
				return nil
			}
			if !resumed && conf.Recycle.Confirms() && w.hold(session) {
				return errHeld
			}
			return w.stopReplaced(ctx, session)
		},
		FromServing: resumed,
	})
	return healthcheckingStarted, err
}

// stoppingFirst counts the alive sessions among replaced that stop before their replacement
// serves (recycle.replace: stop_first; they share its branch, and so its configuration)
func stoppingFirst(replaced []*models.Session) int {
	count := 0
	for _, s := range replaced {
		if s.IsAlive() && s.GetConfiguration().Recycle.StopsFirst() {
			count++
		}
	}
	return count
}

// hold makes session wait for a builder to switch to it before it replaces the alive sessions
// it replaces (recycle.replace: confirm). Another held session among them stops now: it never
// served, and this one is newer. False when nothing alive is left to replace: it starts.
func (w *SessionBuildWorker) hold(session *models.Session) bool {
	waiting := []*models.Session{}
	for _, replaced := range session.GetReplaces() {
		if !replaced.IsAlive() {
			continue
		}
		if replaced.IsHeld() {
			session.LogInfo([]byte(fmt.Sprintf("Stopping session %s, which waited to replace the running one: this one is newer", replaced.UUID)))
			replaced.LogInfo([]byte(fmt.Sprintf("Stopping: session %s, of a newer commit, waits in its place", session.UUID)))
			replaced.SetKillReason(models.KillReasonReplaced)
			replaced.SetReplacedBy(session)
			w.mediator.DestroySession.Enqueue(replaced, nil)
			continue
		}
		waiting = append(waiting, replaced)
	}
	if len(waiting) == 0 {
		return false
	}
	session.Hold(waiting)
	for _, replaced := range waiting {
		session.LogInfo([]byte(fmt.Sprintf("Built: waiting for a builder to switch to it (recycle.replace: confirm); session %s serves meanwhile", replaced.UUID)))
		replaced.LogInfo([]byte(fmt.Sprintf("Session %s, of commit %s, is built and waits for a builder to switch to it", session.UUID, session.CommitID)))
	}
	return true
}

// replacedStopPoll is how often stopReplaced looks at the status of a session it stops
var replacedStopPoll = 200 * time.Millisecond

// stopReplaced stops the sessions that session replaces, and waits for them to stop
// (recycle.replace: stop_first). Their visitors follow the new session meanwhile: they
// see it build, then get it. A stop that fails is logged, and the start goes on: the
// processes Polo started in the background are gone anyway.
func (w *SessionBuildWorker) stopReplaced(ctx context.Context, session *models.Session) error {
	for _, replaced := range session.GetReplaces() {
		if !replaced.IsAlive() {
			continue
		}
		session.LogInfo([]byte(fmt.Sprintf("Stopping session %s, which this one replaces (recycle.replace: stop_first)", replaced.UUID)))
		replaced.LogInfo([]byte(fmt.Sprintf("Stopping: session %s replaces this one, and starts once this one is stopped", session.UUID)))
		replaced.SetKillReason(models.KillReasonReplaced)
		replaced.SetReplacedBy(session)
		stopped := make(chan struct{})
		w.mediator.DestroySession.Enqueue(replaced, func(*models.Session) { close(stopped) })
		ticker := time.NewTicker(replacedStopPoll)
	wait:
		for {
			select {
			case <-stopped:
				break wait
			case <-ticker.C:
				// Also when somebody else stopped it first (no callback then)
				switch replaced.GetStatus() {
				case models.SessionStatusStopped:
					break wait
				case models.SessionStatusStopFailed:
					session.LogWarn([]byte(fmt.Sprintf("Session %s did not stop cleanly: starting anyway", replaced.UUID)))
					break wait
				}
			case <-ctx.Done():
				ticker.Stop()
				return ctx.Err()
			}
		}
		ticker.Stop()
		session.LogInfo([]byte(fmt.Sprintf("Session %s stopped", replaced.UUID)))
	}
	return nil
}

func (w *SessionBuildWorker) execWarmups(ctx context.Context, session *models.Session, conf models.ApplicationConfiguration) error {
	calcWarmupMetrics := models.NewMetricsForSession(session)("Warmup")
	defer calcWarmupMetrics()

	warmups := conf.Warmup
	time.Sleep(1 * time.Second)

	for _, warmup := range warmups.URLs {
		select {
		case <-ctx.Done():
			return context.Canceled
		default:
			status := session.GetStatus()
			// The warmup is permitted while the session is building or availble
			if status != models.SessionStatusStarting && status != models.SessionStatusStarted {
				return ErrWrongSessionState
			}

			success, url, err := w.execWarmup(ctx, session, conf, warmup, warmups)
			if !success {
				if err != nil {
					session.LogError([]byte(fmt.Sprintf("Cannot execute warmup of URL %s: %s", url, err.Error())))
				} else {
					session.LogError([]byte(fmt.Sprintf("Cannot execute warmup of URL %s", url)))
				}
			}
		}
	}

	return nil
}

func (w *SessionBuildWorker) execWarmup(ctx context.Context, session *models.Session, conf models.ApplicationConfiguration, warmup models.Warmup, warmups models.Warmups) (bool, string, error) {
	retryCount := 0

	for {
		url := session.Variables.ApplyTo(warmup.URL)
		session.LogTrace([]byte(fmt.Sprintf("Requesting warmup URL %s", url)))

		success, err := probe(warmup.RequestConfiguration, url, conf.Headers, conf.Host)
		if success {
			return true, url, nil
		}

		retryCount++
		session.LogTrace([]byte(fmt.Sprintf("Warmup error: %s", err.Error())))

		if retryCount >= warmups.MaxRetries {
			return false, url, fmt.Errorf("Warmup did not return successfull status code")
		}

		select {
		case <-ctx.Done():
			return false, url, ctx.Err()
		case <-time.After(time.Duration(warmups.RetryInterval) * time.Second):
		}
	}
}
