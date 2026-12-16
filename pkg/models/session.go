package models

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fatih/color"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	integrations_models "github.com/wufe/polo/pkg/integrations/models"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models/output"
	"github.com/wufe/polo/pkg/utils"
)

const (
	// SessionStatusStarting - When the session is being built
	SessionStatusStarting SessionStatus = "starting"
	// SessionStatusStarted - When the session has been built
	// and the session is available to be proxied to
	SessionStatusStarted SessionStatus = "started"
	// SessionStatusStartFailed - When the session build process failed
	SessionStatusStartFailed SessionStatus = "start_failed"
	// SessionStatusStopFailed - When the session stop process failed
	SessionStatusStopFailed SessionStatus = "stop_failed"
	// SessionStatusStopping - When the session is being stopped
	SessionStatusStopping SessionStatus = "stopping"
	// SessionStatusStopped - When the session has been stopped successfully
	SessionStatusStopped SessionStatus = "stopped"
	// SessionStatusDegraded - When the healthcheck failed
	// and the session is NOT available to be proxied to
	SessionStatusDegraded SessionStatus = "degraded"

	// LogTypeStdin is the command being executed
	LogTypeStdin LogType = "stdin"
	// LogTypeStdout is the output printed on the stdout
	LogTypeStdout LogType = "stdout"
	// LogTypeStderr is the output printed on the stderr
	LogTypeStderr LogType = "stderr"

	// KillReasonNone - The reason has not been set. Maybe because there has not been a kill yet
	KillReasonNone KillReason = ""
	// KillReasonStopped - The session has been manually stopped by the user
	KillReasonStopped KillReason = "stopped"
	// KillReasonBuildFailed - The session has been killed because its build process failed
	KillReasonBuildFailed KillReason = "build_failed"
	// KillReasonHealthcheckFailed - The session has been killed because the healthcheck process
	// could not check the service reachability. It depends on user-provided configuration
	KillReasonHealthcheckFailed KillReason = "healthcheck_failed"
	// KillReasonReplaced - Means the session is going to be replaced with an updated one
	KillReasonReplaced KillReason = "replaced"

	// SessionBuildContextKey is the name of the shared BUILD context.
	// It is shared to allow an early session destruction to stop a running build of a session
	SessionBuildContextKey string = "build"
	// SessionBackgroundContextKey is the context of the readers of the output of the
	// background processes: cancelled once they are stopped
	SessionBackgroundContextKey string = "background"
)

var (
	stdinColor    = color.New(color.BgHiCyan, color.FgBlack)
	traceColor    = color.New(color.FgHiMagenta)
	debugColor    = color.New(color.BgHiBlue, color.FgWhite)
	infoColor     = color.New(color.FgBlack)
	warnColor     = color.New(color.FgHiYellow)
	errorColor    = color.New(color.FgHiRed)
	criticalColor = color.New(color.BgHiRed, color.FgBlack)
	pointerColor  = color.New(color.FgHiBlack)
)

// SessionStatus is the status of the session
type SessionStatus string

func (status SessionStatus) String() string {
	return string(status)
}

// IsAlive states whether the session is started or about be started
func (status SessionStatus) IsAlive() bool {
	return status != SessionStatusStartFailed &&
		status != SessionStatusStopFailed &&
		status != SessionStatusStopped &&
		status != SessionStatusStopping
}

// KillReason states the reason why a session has been killed
type KillReason string

// PreventsRebuild checks if the reason why this session has been killed
// prevents another build with the same checkout to be built
func (reason KillReason) PreventsRebuild() bool {
	return reason == KillReasonStopped ||
		reason == KillReasonBuildFailed
}

// Session is a process on which an application is available.
// When a session is started it gets built starting from a branch,
// and when all is ready the reverse proxy will start pointing to it.
type Session struct {
	utils.RWLocker  `json:"-"`
	UUID            string       `json:"uuid"`
	Alias           string       `json:"alias"`
	DisplayName     string       `json:"displayName"`
	Port            int          `json:"port"`
	ApplicationName string       `json:"applicationName"`
	Application     *Application `json:"-"`
	configuration   ApplicationConfiguration
	Status          SessionStatus                `json:"status"`
	CommitID        string                       `json:"commitID"` // The object to be checked out (branch/tag/commit id)
	Checkout        string                       `json:"checkout"`
	Commit          object.Commit                `json:"commit"`
	Folder          string                       `json:"folder"`
	Variables       Variables                    `json:"variables"`
	Metrics         []Metric                     `json:"metrics"`
	Integrations    *integrations_models.Session `json:"integrations"`
	// Background are the commands left running for the session (fire_and_forget)
	Background []BackgroundProcess `json:"background,omitempty"`
	// Held is set on a new commit of a branch with recycle.replace: confirm, built and waiting
	// for a builder to switch to it: confirmed, it stops the sessions it replaces (HeldReplaces,
	// their UUIDs) and starts serving. Both are kept, so that a restart waits again
	Held         bool     `json:"held,omitempty"`
	HeldReplaces []string `json:"heldReplaces,omitempty"`
	// Paths are the application's paths the session is checked out with (none: the whole
	// repository). Kept, so that the watch builds a watched branch again once they change,
	// even without a new commit, restarts included
	Paths []string `json:"paths,omitempty"`
	// Repository is the polo.yaml of the application's folder the session was checked out with
	// (nil: none, or left out): it takes priority over the application's options. Kept as
	// written, so that a restart takes it again
	Repository     *RepositoryFile `json:"repository,omitempty"`
	Context        *contextStore   `json:"-"`
	L4Forwards     []*L4Forward    `json:"-"`
	logs           []Log
	shortUUID      string
	createdAt      time.Time
	inactiveAt     time.Time
	maxAge         int
	startupRetries int
	killReason     KillReason
	// If set, states that this session replaces a previous one
	replaces   []*Session
	replacedBy *Session
	// heldBy is the held session waiting to replace this one (recycle.replace: confirm)
	heldBy *Session
	// progress is where the session is while it starts, for the helper of the one it replaces
	progress               *sessionProgress
	diagnostics            []DiagnosticsData
	bus                    *SessionLifetimeEventBus
	log                    logging.Logger
	tty                    utils.TTYOutput
	advancedTerminalOutput bool
	clock                  utils.Clock
}

// BackgroundProcess is a command left running for a session (fire_and_forget): the leader of
// its process group, and the file its output goes to. Persisted, so that a restarted Polo
// can still follow and stop it.
type BackgroundProcess struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
	Log     string `json:"log"`
}

// L4Forward is a struct which represents a Level 4 forwarding
// A forwarding should get activated when the healthcheck has finished successfully
// and the traffic needs to be forwarded through these protocols
type L4Forward struct {
	sync.RWMutex
	IsActive        bool
	Forwarder       utils.Forwarder
	Protocol        string
	SourceHost      string
	SourcePort      string
	DestinationHost string
	DestinationPort string
}

func (f *L4Forward) Activate(onClientConnectCallback func(address string)) error {
	f.Lock()
	defer f.Unlock()

	if strings.ContainsAny(f.SourceHost, "{}") {
		return fmt.Errorf("cannot use %s as source host: placeholder not yet resolved", f.SourceHost)
	}

	if strings.ContainsAny(f.SourcePort, "{}") {
		return fmt.Errorf("cannot use %s as source port: placeholder not yet resolved", f.SourcePort)
	}

	if strings.ContainsAny(f.DestinationHost, "{}") {
		return fmt.Errorf("cannot use %s as destination host: placeholder not yet resolved", f.DestinationHost)
	}

	if strings.ContainsAny(f.DestinationPort, "{}") {
		return fmt.Errorf("cannot use %s as destination port: placeholder not yet resolved", f.DestinationPort)
	}

	if f.IsActive {
		return nil
	}

	var forwarder utils.Forwarder
	var err error
	if strings.ToLower(f.Protocol) == "tcp" {
		forwarder, err = utils.ForwardTCP(
			fmt.Sprintf("%s:%s", f.SourceHost, f.SourcePort),
			fmt.Sprintf("%s:%s", f.DestinationHost, f.DestinationPort),
		)
	} else {
		forwarder, err = utils.ForwardUDP(
			fmt.Sprintf("%s:%s", f.SourceHost, f.SourcePort),
			fmt.Sprintf("%s:%s", f.DestinationHost, f.DestinationPort),
		)
	}

	if err != nil {
		return err
	}

	f.IsActive = true
	f.Forwarder = forwarder
	forwarder.OnConnect(onClientConnectCallback)

	return nil
}

func (f *L4Forward) Deactivate() {
	f.Lock()
	defer f.Unlock()

	if !f.IsActive {
		return
	}

	f.Forwarder.Close()
	f.IsActive = false
	f.Forwarder = nil
}

func (f *L4Forward) RefreshWithVariables(vars Variables) {
	f.SourceHost = vars.ApplyTo(f.SourceHost)
	f.SourcePort = vars.ApplyTo(f.SourcePort)
	f.DestinationHost = vars.ApplyTo(f.DestinationHost)
	f.DestinationPort = vars.ApplyTo(f.DestinationPort)
}

// Variables are those variables used by a single session.
// May contain data put by the session build process
// or the output of build commands
type Variables map[string]string

// ApplyTo allows a string with placeholders to get
// those placeholders replaced by corresponding variables
func (v Variables) ApplyTo(str string) string {
	for key, value := range v {
		str = strings.ReplaceAll(str, fmt.Sprintf("{{%s}}", key), value)
	}
	return str
}

// newSession builds a session starting from a pre-built one.
// It is useful to set variable that needs to be set at initialization time
func newSession(
	session *Session,
	mutexBuilder utils.MutexBuilder,
	logger logging.Logger,
	advancedTerminalOutput bool,
) *Session {
	session.log = logger
	session.shortUUID = strings.Split(session.UUID, "-")[0]
	session.RWLocker = mutexBuilder()
	if session.bus == nil {
		session.bus = NewSessionBuildEventBus(mutexBuilder)
	}
	if session.ApplicationName == "" {
		session.ApplicationName = session.Application.GetConfiguration().Name
	}
	session.Status = SessionStatusStarting
	if session.logs == nil {
		session.logs = []Log{}
	}
	if len(session.Variables) == 0 {
		session.Variables = make(map[string]string)
	}
	if session.Metrics == nil {
		session.Metrics = []Metric{}
	}

	session.Integrations = integrations_models.NewSession(session.Integrations)

	if session.clock == nil {
		session.clock = utils.RealClock{}
	}
	session.createdAt = session.clock.Now()
	session.killReason = KillReasonNone
	// Each attempt starts again from the beginning
	if session.progress == nil {
		session.progress = &sessionProgress{}
	} else {
		session.progress.reset()
	}
	session.Context = NewContextStore(mutexBuilder)
	if session.Application != nil {
		session.configuration = session.getMatchingConfiguration()

		session.InitializeL4Forwards()
	}
	if session.diagnostics == nil {
		session.diagnostics = []DiagnosticsData{}
	}
	if session.replaces == nil {
		session.replaces = []*Session{}
	}

	if session.tty == nil {
		// checking if the tty is nil, because if it is not it means
		// that this is a retried session and the tty has already been set
		session.tty = utils.NewTTYOutput()
	}
	session.advancedTerminalOutput = advancedTerminalOutput

	return session
}

// InitializeL4Forwards gets called when a session gets built or
// when a session has already been built, like when Polo shuts down,
// a session is still alive, and when it goes up again, the session gets resumed.
// In this case the newSession gets called but no application has already been associated
// so we try to initialize the level 4 forwards a second time.
func (session *Session) InitializeL4Forwards() {
	if len(session.L4Forwards) == 0 {
		for _, f := range session.Application.L4Forwards {
			session.L4Forwards = append(session.L4Forwards, &L4Forward{
				IsActive:        false,
				Protocol:        f.protocol,
				SourceHost:      f.sourceHost,
				SourcePort:      f.sourcePort,
				DestinationHost: f.destinationHost,
				DestinationPort: f.destinationPort,
			})
		}
	}
}

func (session *Session) GetCreatedAt() time.Time {
	session.RLock()
	defer session.RUnlock()
	return session.createdAt
}

// ToOutput converts this model into an output model
func (session *Session) ToOutput() output.Session {
	return *MapSession(session)
}

// SetReplaces thread-safely sets the session which will be replaced
// when this session will go online
func (session *Session) SetReplaces(replaces []*Session) {
	session.log.Trace("Setting replaces")
	session.Lock()
	defer session.Unlock()
	if replaces == nil {
		session.replaces = []*Session{}
	} else {
		session.replaces = replaces
	}
}

// GetReplaces thread-safely retrieves the session which will be replaced
// when this session will go online
func (session *Session) GetReplaces() []*Session {
	session.RLock()
	defer session.RUnlock()
	return session.replaces
}

// SetReplacedBy thread-safely sets the UUID of the session by which
// this session has been replaced
func (session *Session) SetReplacedBy(newSession *Session) {
	session.Lock()
	defer session.Unlock()
	session.replacedBy = newSession
}

// GetReplacedBy thread-safely retrieves the UUID of the session by which
// this session has been replaced
func (session *Session) GetReplacedBy() *Session {
	session.RLock()
	defer session.RUnlock()
	return session.replacedBy
}

// Hold marks the session as built and waiting for a builder to switch to it, in place of
// replaced (recycle.replace: confirm); each of them knows it is waited on
func (session *Session) Hold(replaced []*Session) {
	uuids := make([]string, 0, len(replaced))
	for _, r := range replaced {
		uuids = append(uuids, r.UUID)
	}
	session.Lock()
	session.Held = true
	session.HeldReplaces = uuids
	session.replaces = replaced
	session.Unlock()
	for _, r := range replaced {
		r.Lock()
		r.heldBy = session
		r.Unlock()
	}
}

// Unhold ends the wait of a held session: false when it was not held (confirmed already)
func (session *Session) Unhold() bool {
	session.Lock()
	if !session.Held {
		session.Unlock()
		return false
	}
	session.Held = false
	session.HeldReplaces = nil
	replaced := session.replaces
	session.Unlock()
	for _, r := range replaced {
		r.Lock()
		if r.heldBy == session {
			r.heldBy = nil
		}
		r.Unlock()
	}
	return true
}

// GetPaths returns the application's paths the session is checked out with
func (session *Session) GetPaths() []string {
	session.RLock()
	defer session.RUnlock()
	return session.Paths
}

// SetPaths records the application's paths the session is checked out with
func (session *Session) SetPaths(paths []string) {
	session.Lock()
	defer session.Unlock()
	session.Paths = paths
}

// IsHeld tells whether the session waits for a builder to switch to it
func (session *Session) IsHeld() bool {
	session.RLock()
	defer session.RUnlock()
	return session.Held
}

// GetHeldBy returns the held session waiting to replace this one, nil when there is none
func (session *Session) GetHeldBy() *Session {
	session.RLock()
	defer session.RUnlock()
	return session.heldBy
}

// GetConfiguration allows to retrieve the CURRENT configuration in a thread-safe manner.
// This configuration gets replaced whenever there's an update by the user.
// So it is advisable to not store indefinitely this configuration, but to ask for it when needed
func (session *Session) GetConfiguration() ApplicationConfiguration {
	session.log.Trace("Getting session configuration")
	session.RLock()
	defer session.RUnlock()
	return session.configuration
}

// InitializeConfiguration gets called whenever a secondary actor knows
// that application's configuration changed.
// This allows the session to get its matching configuration
func (session *Session) InitializeConfiguration() {
	session.Lock()
	defer session.Unlock()
	session.configuration = session.getMatchingConfiguration()
}

// getMatchingConfiguration is the configuration of the session's application for its
// checkout, with the overrides of its branch, and over them what the polo.yaml of its
// repository says (unless the configuration leaves it out)
func (session *Session) getMatchingConfiguration() ApplicationConfiguration {
	conf := session.Application.ConfigurationFor(session.Checkout)
	if session.Repository != nil && conf.UsesRepositoryConfiguration() {
		// Read when the session was built: what fails now failed then, and the file was left out
		if repository, _, err := session.Repository.Parse(); err == nil {
			conf.ApplyRepository(repository)
		}
	}
	return conf
}

// WatchIgnore is the watch_ignore that decides whether a new commit of the session's checkout
// builds it again: the one of the polo.yaml the session was built from, when the file sets one,
// else the application's
func (session *Session) WatchIgnore() []string {
	session.RLock()
	defer session.RUnlock()
	if session.Application == nil {
		return nil
	}
	return session.getMatchingConfiguration().WatchIgnore
}

// GetRepository is the polo.yaml of the repository the session takes (nil: none)
func (session *Session) GetRepository() *RepositoryFile {
	session.RLock()
	defer session.RUnlock()
	return session.Repository
}

// SetRepository records the polo.yaml of the repository the session was checked out with (nil:
// none), and takes it in its configuration
func (session *Session) SetRepository(file *RepositoryFile) {
	session.Lock()
	defer session.Unlock()
	session.Repository = file
	session.configuration = session.getMatchingConfiguration()
}

// SetPort gives the session another port (and its {{port}})
func (session *Session) SetPort(port int) {
	session.Lock()
	session.Port = port
	session.Unlock()
	session.SetVariable("port", fmt.Sprint(port))
}

// ConfigurationFor returns the configuration of the application for a checkout (a branch, a
// tag, a commit): with the overrides of the first branch rule whose test matches it
func (a *Application) ConfigurationFor(checkout string) ApplicationConfiguration {
	baseConfig := a.GetConfiguration()
	branches := baseConfig.Branches
	if branches == nil {
		return baseConfig
	}
	found := false
	var matchingConf SharedConfiguration
	for _, conf := range branches {
		testRE, err := compilePattern(conf.Test)
		if err != nil {
			// Patterns are validated when the configuration is loaded
			continue
		}
		if testRE.MatchString(checkout) {
			matchingConf = conf.SharedConfiguration
			found = true
			break
		}
	}
	if !found {
		return baseConfig
	}
	baseConfig.OverrideWith(matchingConf)
	return baseConfig
}

// LogTag names the session in Polo's log: its application and the first part
// of its UUID ("ibis 3f6cd9c1"). Both are set once, when the session is built.
func (session *Session) LogTag() string {
	return session.ApplicationName + " " + session.shortUUID
}

// The Log* methods store a line in the session logs (the build page shows them, the REST API
// serves them as they are) and write it in Polo's log too, as "[<LogTag>] message", at its
// level. The output of the commands goes to Polo's log at debug level only: it is in the
// session logs already, and it would flood Polo's log.

// LogCritical logs a message to stdout and stores it in the session logs slice
func (session *Session) LogCritical(message []byte) {
	session.Lock()
	defer session.Unlock()

	session.log.Errorf("[%s] %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(criticalColor.Sprint(string(message)))
	} else {
		session.appendLog(NewLog(string(message), LogTypeCritical))
	}
}

// LogError logs a message to stdout and stores it in the session logs slice
func (session *Session) LogError(message []byte) {
	session.Lock()
	defer session.Unlock()

	session.log.Errorf("[%s] %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(errorColor.Sprint(string(message)))
	} else {
		session.appendLog(NewLog(string(message), LogTypeError))
	}
}

// LogWarn logs a message to stdout and stores it in the session logs slice
func (session *Session) LogWarn(message []byte) {
	session.Lock()
	defer session.Unlock()

	session.log.Warnf("[%s] %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(warnColor.Sprint(string(message)))
	} else {
		session.appendLog(NewLog(string(message), LogTypeWarn))
	}
}

// LogInfo logs a message to stdout and stores it in the session logs slice
func (session *Session) LogInfo(message []byte) {
	session.Lock()
	defer session.Unlock()

	session.log.Infof("[%s] %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(infoColor.Sprint(string(message)))
	} else {
		session.appendLog(NewLog(string(message), LogTypeInfo))
	}
}

// LogDebug logs a message to stdout and stores it in the session logs slice
func (session *Session) LogDebug(message []byte) {
	session.Lock()
	defer session.Unlock()

	session.log.Debugf("[%s] %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(debugColor.Sprint(string(message)))
	} else {
		session.appendLog(NewLog(string(message), LogTypeDebug))
	}
}

// LogTrace logs a message to stdout and stores it in the session logs slice
func (session *Session) LogTrace(message []byte) {
	session.Lock()
	defer session.Unlock()

	session.log.Tracef("[%s] %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(traceColor.Sprint(string(message)))
	} else {
		session.appendLog(NewLog(string(message), LogTypeTrace))
	}
}

// LogStdin logs a command being started ("[ibis 3f6cd9c1] $ make build") and stores it in the session logs slice
func (session *Session) LogStdin(message []byte) {
	session.logStdin(message, false)
}

// LogApplicationStdin is LogStdin for a command left running the application (fire_and_forget):
// its line goes with the application's logs (Log.Application), its arguments may be secrets
func (session *Session) LogApplicationStdin(message []byte) {
	session.logStdin(message, true)
}

func (session *Session) logStdin(message []byte, application bool) {
	session.Lock()
	defer session.Unlock()
	session.log.Infof("[%s] $ %s", session.LogTag(), message)

	if session.advancedTerminalOutput {
		session.logFormattedOutput(stdinColor.Sprint(string(message)))
	} else {
		log := NewLog(string(message), LogTypeStdin)
		log.Application = application
		session.appendLog(log)
	}
}

func (session *Session) logFormattedOutput(message string) error {

	formatted := append(
		[]byte(pointerColor.Sprintf("[%s] ▶ ", time.Now().Format(time.TimeOnly))),
		append(
			[]byte(message),
			[]byte{'\r', '\n'}...,
		)...,
	)

	_, err := session.tty.Write(formatted)
	return err
}

// LogStdout stores a line printed by a command in the session logs slice,
// and logs it at debug level ("[ibis 3f6cd9c1 stdout] line")
func (session *Session) LogStdout(message []byte) {
	session.logOutput(message, LogTypeStdout, false)
}

// LogStderr stores a line a command printed on its stderr in the session logs slice,
// and logs it at debug level ("[ibis 3f6cd9c1 stderr] line")
func (session *Session) LogStderr(message []byte) {
	session.logOutput(message, LogTypeStderr, false)
}

// LogApplicationOutput is LogStdout for what the application prints while it runs (the output
// of a fire_and_forget command): it goes with the application's logs (Log.Application)
func (session *Session) LogApplicationOutput(message []byte) {
	session.logOutput(message, LogTypeStdout, true)
}

func (session *Session) logOutput(message []byte, logType LogType, application bool) {
	session.Lock()
	defer session.Unlock()
	session.log.Debugf("[%s %s] %s", session.LogTag(), logType, message)

	if session.advancedTerminalOutput {
		session.tty.Write(append(message, '\r', '\n'))
	} else {
		log := NewLog(string(message), logType)
		log.Application = application
		session.appendLog(log)
	}
}

// maxSessionLogs caps the logs kept by a session: a long-lived session whose
// healthcheck keeps failing and recovering logs two lines per failure, forever
const maxSessionLogs = 10000

// appendLog stores a log line, dropping the oldest ones past maxSessionLogs.
// The caller holds the lock.
func (session *Session) appendLog(log Log) {
	session.logs = append(session.logs, log)
	if len(session.logs) > maxSessionLogs {
		// Drop a quarter at once, so that the slice gets copied rarely
		kept := maxSessionLogs * 3 / 4
		session.logs = append([]Log(nil), session.logs[len(session.logs)-kept:]...)
	}
}

// ReleaseResources drops what a dead session no longer needs once it leaves the
// in-memory storage: its logs, terminal output, diagnostics, metrics and the links
// to other sessions. What identifies it (UUID, checkout, commit, kill reason) stays.
func (session *Session) ReleaseResources() {
	session.Lock()
	defer session.Unlock()
	session.logs = []Log{}
	if session.tty != nil {
		session.tty.Close()
	}
	session.tty = utils.NewTTYOutput()
	session.tty.Close()
	session.diagnostics = []DiagnosticsData{}
	session.Metrics = []Metric{}
	session.replaces = []*Session{}
	session.replacedBy = nil
	session.heldBy = nil
	session.L4Forwards = nil
}

// DetachCommit copies a commit without its reference to the repository storage
// it was read from. go-git commits point to their storage, and with it to its object
// cache (up to 96 MiB): a session holding a plain copy kept that cache alive.
func DetachCommit(commit *object.Commit) object.Commit {
	return object.Commit{
		Hash:         commit.Hash,
		Author:       commit.Author,
		Committer:    commit.Committer,
		PGPSignature: commit.PGPSignature,
		Message:      commit.Message,
		TreeHash:     commit.TreeHash,
		ParentHashes: append([]plumbing.Hash(nil), commit.ParentHashes...),
	}
}

// MarkAsBeingRequested informs the session that it has been used by a proxy
// so it must reset its inactivity timer, if available
func (session *Session) MarkAsBeingRequested() {
	conf := session.GetConfiguration()
	if session.GetMaxAge() > -1 {
		// Refreshes the inactiveAt field every time someone makes a request to this session
		session.SetInactiveAt(session.clock.Now().Add(time.Second * time.Duration(conf.Recycle.InactivityTimeout)))
		session.SetMaxAge(conf.Recycle.InactivityTimeout)
	}
}

// SetStatus allows to set the session status thread-safely
func (session *Session) SetStatus(status SessionStatus) {
	session.Lock()
	session.log.Tracef("[%s] Updated status from %s to %s", session.LogTag(), session.Status, status)
	defer session.Unlock()
	if !IsSessionTransitionAllowed(session.Status, status) {
		session.log.Debugf("[%s] Unexpected status transition from %s to %s", session.LogTag(), session.Status, status)
	}
	previousStatus := session.Status
	session.Status = status
	session.diagnostics = append(session.diagnostics, DiagnosticsData{
		Action: DiagnosticsActionReplacement,
		When:   time.Now(),
		Field:  "status",
		Value: PrevNextDiagnosticsValue{
			Previous: previousStatus.String(),
			Next:     status.String(),
		},
	})
}

// GetStatus allows to get the session status thread-safely
func (session *Session) GetStatus() SessionStatus {
	session.RLock()
	defer session.RUnlock()
	return session.Status
}

// GetMaxAge allows to retrieve the session max-age thread-safely
func (session *Session) GetMaxAge() int {
	session.RLock()
	defer session.RUnlock()
	return session.maxAge
}

// SetMaxAge allows to set an exact max-age value for the session thread-safely
func (session *Session) SetMaxAge(age int) {
	session.Lock()
	defer session.Unlock()
	session.maxAge = age
}

// GetInactiveAt retrieves the inactive-at value for the session thread-safely
func (session *Session) GetInactiveAt() time.Time {
	session.RLock()
	defer session.RUnlock()
	return session.inactiveAt
}

// SetInactiveAt is the thread-safe setter for InactiveAt
func (session *Session) SetInactiveAt(at time.Time) {
	session.Lock()
	defer session.Unlock()
	session.inactiveAt = at
}

// GetStartupRetriesCount retrieves the current count of startup retries thread-safely
func (session *Session) GetStartupRetriesCount() int {
	session.RLock()
	defer session.RUnlock()
	return session.startupRetries
}

// IncStartupRetriesCount thread-safely increments the current count of startup retries
func (session *Session) IncStartupRetriesCount() {
	session.log.Trace("Incrementing startup retries count")
	session.Lock()
	defer session.Unlock()
	session.startupRetries++
}

// ResetStartupRetriesCount thread-safely resets the current count of startup retries
func (session *Session) ResetStartupRetriesCount() {
	session.Lock()
	defer session.Unlock()
	session.startupRetries = 0
}

// GetKillReason returns the reason why the session has been killed thread-safely.
// Returns KillReasonNone if the session has not been killed
func (session *Session) GetKillReason() KillReason {
	session.log.Trace("Getting kill reason")
	session.RLock()
	defer session.RUnlock()
	return session.killReason
}

// SetKillReason allows to set the session kill reason thread-safely
func (session *Session) SetKillReason(reason KillReason) {
	session.Lock()
	defer session.Unlock()
	session.killReason = reason
}

// SetVariable thread-safely sets a variable value into the session variables dictionary
func (session *Session) SetVariable(k string, v string) {
	session.Lock()
	defer session.Unlock()
	session.Variables[k] = v
}

// GetVariable returns a variable of the session
func (session *Session) GetVariable(k string) (string, bool) {
	session.RLock()
	defer session.RUnlock()
	v, ok := session.Variables[k]
	return v, ok
}

// ApplyVariables replaces the placeholders of str with the variables of the session
func (session *Session) ApplyVariables(str string) string {
	session.RLock()
	defer session.RUnlock()
	return session.Variables.ApplyTo(str)
}

// ResetVariables thread-safely resets the session variables dictionary
// ResetMetrics forgets the metrics of a previous attempt: a retried session measures its new one
func (session *Session) ResetMetrics() {
	session.Lock()
	defer session.Unlock()
	session.Metrics = []Metric{}
}

func (session *Session) ResetVariables() {
	session.log.Trace("Resetting variables")
	session.Lock()
	defer session.Unlock()
	session.Variables = make(map[string]string)
}

// IsAlive thread-safely retrieves if the session is alive or not
func (session *Session) IsAlive() bool {
	session.RLock()
	defer session.RUnlock()
	return session.Status.IsAlive()
}

func (session *Session) GetLogs() []Log {
	session.RLock()
	defer session.RUnlock()
	return session.logs
}

func (session *Session) GetDiagnosticsData() []DiagnosticsData {
	session.RLock()
	defer session.RUnlock()
	return session.diagnostics
}

func (session *Session) GetEventBus() *SessionLifetimeEventBus {
	session.log.Trace("Getting session event bus")
	session.RLock()
	defer session.RUnlock()
	return session.bus
}

func (session *Session) GetTarget() string {
	session.RLock()
	defer session.RUnlock()
	return session.getTargetInternal()
}

func (session *Session) getTargetInternal() string {
	target := session.configuration.Target
	return session.Variables.ApplyTo(target)
}

func (session *Session) GetTTYOutput() utils.TTYOutput {
	session.RLock()
	defer session.RUnlock()
	return session.tty
}

func (session *Session) AddBackgroundProcess(process BackgroundProcess) {
	session.Lock()
	defer session.Unlock()
	session.Background = append(session.Background, process)
}

func (session *Session) GetBackgroundProcesses() []BackgroundProcess {
	session.RLock()
	defer session.RUnlock()
	return append([]BackgroundProcess(nil), session.Background...)
}

// TakeBackgroundProcesses returns the background processes and forgets them
func (session *Session) TakeBackgroundProcesses() []BackgroundProcess {
	session.Lock()
	defer session.Unlock()
	processes := session.Background
	session.Background = nil
	return processes
}
