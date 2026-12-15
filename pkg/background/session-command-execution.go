package background

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/wufe/polo/pkg/logging"

	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/http/net"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

type SessionCommandExecution interface {
	ExecCommand(ctx context.Context, command *models.Command, session *models.Session) error
	// ResumeBackground follows again the output of the background processes of a session
	// loaded after a restart
	ResumeBackground(session *models.Session)
	// StopBackground stops the background processes of a session, the last started first
	StopBackground(session *models.Session)
}

type sessionCommandExecutionImpl struct {
	portRetriever net.PortRetriever
	commandRunner execution.CommandRunner
	configuration *models.RootConfiguration
	// applications are read for the secrets of their configurations (see environment)
	applications *storage.Application
	log          logging.Logger
	// exits keeps how the background processes went wrong (nil: nothing kept)
	exits *storage.BackgroundExits
	// followers are the readers of the output of the background processes, by output file: a
	// channel closed once done; stopping, the processes StopBackground is stopping
	followers sync.Map
	stopping  sync.Map
}

func NewSessionCommandExecution(
	portRetriever net.PortRetriever,
	commandRunner execution.CommandRunner,
	configuration *models.RootConfiguration,
	applications *storage.Application,
	exits *storage.BackgroundExits,
	log logging.Logger,
) SessionCommandExecution {
	return &sessionCommandExecutionImpl{
		portRetriever: portRetriever,
		commandRunner: commandRunner,
		applications:  applications,
		configuration: configuration,
		exits:         exits,
		log:           log,
	}
}

func (ce *sessionCommandExecutionImpl) ExecCommand(ctx context.Context, command *models.Command, session *models.Session) error {
	builtCommand, err := ce.buildCommand(command.Command, session)
	if err != nil {
		return err
	}

	if command.FireAndForget {
		return ce.startBackground(command, session, builtCommand)
	}

	cmdCtx := ctx
	if command.Timeout > 0 {
		timeoutCtx, cancel := context.WithTimeout(ctx, time.Duration(command.Timeout)*time.Second)
		defer cancel()
		cmdCtx = timeoutCtx
	}

	cmd := ParseCommandContext(cmdCtx, builtCommand)
	cmd.Env = ce.environment(command, session)
	cmd.Dir = getWorkingDir(session.Folder, command.WorkingDir)

	session.LogStdin([]byte(builtCommand))

	if ce.configuration.Global.FeaturesPreview.AdvancedTerminalOutput {
		outputBuffer := session.GetTTYOutput()
		lines := execution.NewLineWriter(func(line string) {
			parseSessionCommandOuput(session, command, line)
		})
		err = ce.commandRunner.ExecPTY(cmdCtx, cmd, func(chunk []byte) {
			if _, err := outputBuffer.Write(chunk); err != nil {
				ce.log.Warnf("Error writing to PTY output buffer: %s", err)
			}
			lines.Write(chunk)
		})
		lines.Flush()
	} else {
		err = ce.commandRunner.ExecCmds(cmdCtx, func(line *execution.StdLine) {
			if line.Type == execution.StdTypeOut {
				session.LogStdout([]byte(line.Line))
			} else {
				session.LogStderr([]byte(line.Line))
			}
			parseSessionCommandOuput(session, command, line.Line)
		}, cmd)
	}

	return err
}

// environment is what a command runs with: Polo's environment, then the command's variables
// (of two with the same name, the last one counts); with global.force_colors, the variables that
// turn the colours on come first, so that either may set them otherwise.
//
// Polo's environment is that of its service (SelfHost: polo/.env), with the secrets its
// configuration reads: the variables those name (${ENV_VAR}: the tokens and the cookie secret of
// global.auth, the OIDC and webhook secrets, the password of every application's credentials)
// are left out. A build runs code nobody reads (the install scripts of its dependencies), and a
// builder's token, or the key of a remote, would let it act as that builder or on the vault.
// Only Polo's git commands get the password (see TD-007). A command that does need one of them
// names it in its own environment (TOKEN=${POLO_CI_TOKEN}: see buildEnvironmentVariables).
func (ce *sessionCommandExecutionImpl) environment(command *models.Command, session *models.Session) []string {
	variables := ce.buildEnvironmentVariables(command.Environment, session)
	environ := withoutVariables(os.Environ(), ce.secretVariables(session))
	var env []string
	if ce.configuration.Global.ForceColors {
		env = append(env, colorEnvironment(environ, variables)...)
	}
	env = append(env, environ...)
	return append(env, variables...)
}

// secretVariables are the variables the secrets of the configuration read, of every
// application: one application's build must not see another's key either
func (ce *sessionCommandExecutionImpl) secretVariables(session *models.Session) []string {
	names := []string{}
	if ce.configuration != nil {
		names = append(names, ce.configuration.Global.SecretVariables()...)
	}
	// Its own as it is now (the configuration may have changed since the storage's copy)
	names = append(names, session.GetConfiguration().SecretVariables()...)
	if ce.applications != nil {
		for _, application := range ce.applications.GetAll() {
			names = append(names, application.GetConfiguration().SecretVariables()...)
		}
	}
	return names
}

func withoutVariables(environ []string, names []string) []string {
	if len(names) == 0 {
		return environ
	}
	return slices.DeleteFunc(environ, func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return slices.Contains(names, name)
	})
}

// forcedColors turn the colours on in the tools that leave them out when their output is not a
// terminal: Node's (chalk, picocolors: pnpm, Vite) with FORCE_COLOR, those following
// https://bixense.com/clicolors/ (termenv, Rust's) with CLICOLOR_FORCE. Go's fatih/color
// ignores both: it colours on a terminal only
var forcedColors = []string{"FORCE_COLOR=1", "CLICOLOR_FORCE=1"}

// colorEnvironment is forcedColors, or nothing when an environment sets NO_COLOR (https://no-color.org)
func colorEnvironment(environments ...[]string) []string {
	for _, environment := range environments {
		for _, variable := range environment {
			if value, ok := strings.CutPrefix(variable, "NO_COLOR="); ok && value != "" {
				return nil
			}
		}
	}
	return forcedColors
}

// buildEnvironmentVariables are the command's own variables (its environment): in their values,
// ${ENV_VAR} reads Polo's whole environment, the secrets left out of the rest included (the
// command opted in by naming them), then the placeholders are replaced. In this order, so that the
// value of a placeholder (an output variable: what the build printed, code nobody reads) cannot
// name a secret to be expanded.
func (ce *sessionCommandExecutionImpl) buildEnvironmentVariables(variables []string, session *models.Session) []string {
	ret := []string{}
	for _, variable := range variables {
		if name, value, ok := strings.Cut(variable, "="); ok {
			variable = name + "=" + utils.ExpandVariables(value)
		}
		ret = append(ret, session.Variables.ApplyTo(variable))
	}
	return ret
}

func (ce *sessionCommandExecutionImpl) buildCommand(command string, session *models.Session) (string, error) {
	ce.addPortsOnDemand(command, session)
	command = session.Variables.ApplyTo(command)
	return strings.TrimSpace(command), nil
}

func (ce *sessionCommandExecutionImpl) addPortsOnDemand(input string, session *models.Session) (string, error) {
	conf := session.GetConfiguration()
	re := regexp.MustCompile(`{{(port\d*)}}`)
	matches := re.FindAllStringSubmatch(input, -1)
	for _, match := range matches {
		portVariable := match[1]
		if _, ok := session.Variables[portVariable]; !ok {
			port, err := ce.portRetriever.GetFreePort(conf.Port)
			if err != nil {
				return "", err
			}
			session.SetVariable(portVariable, fmt.Sprint(port))
		}
	}
	return input, nil
}

func ParseCommandContext(context context.Context, command string) *exec.Cmd {
	var rawCmd []string

	if runtime.GOOS == "windows" {
		rawCmd = []string{"cmd", "/S", "/C"}
	} else {
		rawCmd = []string{"/bin/sh", "-c"}
	}

	rawCmd = append(rawCmd, command)

	return exec.CommandContext(context, rawCmd[0], rawCmd[1:]...)
}

// backgroundStopGrace is how long a background process gets to exit before being killed
const backgroundStopGrace = 5 * time.Second

// followerWait is how long StopBackground waits for the readers of the output of the processes
// it stopped to get to its end (and to tell how those it found ended had ended)
const followerWait = 3 * time.Second

// groupPollInterval is how often a follower checks whether the processes of a group are gone
const groupPollInterval = 500 * time.Millisecond

// exitLinesInLog is how many of the lines kept of a background process that went wrong go to
// Polo's log too, where they are looked for first (all of them are in polo.db, see keepExit)
const exitLinesInLog = 20

// backgroundCommand is how a fire_and_forget command runs: in a shell, as the others
// (ParseCommandContext), inside one more shell that writes its exit code into statusPath once
// it ends and exits with it. Polo learns it so even after a restart, when the process is not its
// child any more (it only sees it gone). The shell around dies with the group when Polo stops it,
// without writing anything: Polo knows why then. Not on Windows (cmd.exe)
func backgroundCommand(command string, statusPath string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return ParseCommandContext(context.Background(), command)
	}
	return exec.Command("/bin/sh", "-c", backgroundWrapper, "polo", command, statusPath)
}

// backgroundWrapper is the script of the shell around a fire_and_forget command
const backgroundWrapper = `/bin/sh -c "$1"; status=$?; echo "$status" > "$2"; exit "$status"`

// outputFiles are the files of a background process whose output goes to logPath: the output,
// the part of it before its last rotation (and the copy being made of it), its exit code
func outputFiles(logPath string) []string {
	rotated := execution.RotatedPath(logPath)
	return []string{logPath, rotated, rotated + ".part", execution.StatusPath(logPath)}
}

func removeOutputFiles(logPath string) {
	for _, path := range outputFiles(logPath) {
		os.Remove(path)
	}
}

// startBackground starts a fire_and_forget command and leaves it running: its output keeps
// going to the session logs, and it gets stopped with the session
func (ce *sessionCommandExecutionImpl) startBackground(command *models.Command, session *models.Session, builtCommand string) error {
	// Next to the session folders, not inside: the checkout stays clean
	logFolder := filepath.Join(filepath.Dir(session.Folder), ".polo-background")
	if err := os.MkdirAll(logFolder, 0755); err != nil {
		return fmt.Errorf("could not create the folder of the background logs: %w", err)
	}
	logPath := filepath.Join(logFolder, fmt.Sprintf("%s-%d.log", session.UUID, len(session.GetBackgroundProcesses())))
	// What an earlier process of the session left at this place (Polo stopped before removing
	// it) is not this one's output
	removeOutputFiles(logPath)

	cmd := backgroundCommand(builtCommand, execution.StatusPath(logPath))
	cmd.Env = ce.environment(command, session)
	cmd.Dir = getWorkingDir(session.Folder, command.WorkingDir)

	// What runs in the background is the application: its line and its output are its logs
	session.LogApplicationStdin([]byte(builtCommand))
	pid, exited, err := execution.StartBackground(cmd, logPath)
	if err != nil {
		return fmt.Errorf("could not start the background command: %w", err)
	}
	process := models.BackgroundProcess{PID: pid, Command: builtCommand, Log: logPath}
	session.AddBackgroundProcess(process)
	session.LogInfo([]byte(fmt.Sprintf("Running in the background (pid %d)", pid)))

	ce.startFollowing(session, command, process, 0, exited)
	return nil
}

// backgroundContext returns the context of the readers of the background output of session
func backgroundContext(session *models.Session) context.Context {
	if ctx, _, ok := session.Context.TryGet(models.SessionBackgroundContextKey); ok && ctx.Err() == nil {
		return ctx
	}
	ctx, cancel := context.WithCancel(context.Background())
	session.Context.Add(models.SessionBackgroundContextKey, ctx, cancel)
	return ctx
}

// startFollowing follows a background process in a goroutine of its own, which StopBackground
// may wait for (followers)
func (ce *sessionCommandExecutionImpl) startFollowing(session *models.Session, command *models.Command, process models.BackgroundProcess, offset int64, exited <-chan error) {
	done := make(chan struct{})
	ce.followers.Store(process.Log, done)
	go func() {
		defer func() {
			ce.followers.CompareAndDelete(process.Log, done)
			close(done)
		}()
		ce.follow(session, command, process, offset, exited)
	}()
}

// follow writes the output of a background process into the session logs, rotating its file
// (logs.rotate_size), until every process of its group is gone or the session stops following
// it; then it tells how it ended (see ended). exited is the result of its Wait, nil when Polo
// is not its parent (after a restart)
func (ce *sessionCommandExecutionImpl) follow(session *models.Session, command *models.Command, process models.BackgroundProcess, offset int64, exited <-chan error) {
	ctx, stop := context.WithCancel(backgroundContext(session))
	defer stop()

	gone := make(chan execution.ExitStatus, 1)
	go func() {
		status := execution.ExitStatus{}
		if exited != nil {
			select {
			case err := <-exited:
				status = execution.StatusOfWait(err)
			case <-ctx.Done():
				return
			}
		}
		// The shell may be gone and what it started not (go run's program, left orphaned): the
		// command has ended once they all are
		for execution.ProcessTreeAlive(process.PID) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(groupPollInterval):
			}
		}
		gone <- status
		stop()
	}()

	advanced := ce.configuration.Global.FeaturesPreview.AdvancedTerminalOutput
	crash := execution.NewCrashWatch(exitLines(session))
	lines := execution.NewLineWriter(func(line string) {
		crash.Line(line)
		if !advanced {
			session.LogApplicationOutput([]byte(line))
		}
		parseSessionCommandOuput(session, command, line)
	})
	// Asked at each look: a change of the configuration applies to the processes running
	rotateAt := func() int64 { return session.GetConfiguration().Logs.RotateBytes() }
	execution.FollowRotating(ctx, process.Log, offset, rotateAt, func(chunk []byte) {
		if advanced {
			session.GetTTYOutput().Write(chunk)
		}
		lines.Write(chunk)
	})
	lines.Flush()

	select {
	case status := <-gone:
		ce.ended(session, process, status, crash)
	default:
	}
}

// ended tells how a background process ended, once its output has been read. Stopped by Polo
// (StopBackground), it is kept only when the session failed its health check; ended by its
// session's stop commands, nothing is said, as before; ended by itself, Polo says how (its exit
// code: the status file of its shell, else its Wait), and keeps its last lines when it is not 0
func (ce *sessionCommandExecutionImpl) ended(session *models.Session, process models.BackgroundProcess, status execution.ExitStatus, crash *execution.CrashWatch) {
	if written := execution.ReadExitStatus(execution.StatusPath(process.Log)); written.Known {
		status = written
	}
	failedHealthcheck := session.GetKillReason() == models.KillReasonHealthcheckFailed
	if running, stopped := ce.stopping.LoadAndDelete(process.Log); stopped {
		if failedHealthcheck {
			processes, _ := running.([]string)
			ce.keepExit(session, process, status, models.BackgroundExitHealthcheckFailed, crash, processes)
		}
		return
	}
	// Its session stops (its stop commands end it), unless the session failed: then it may have
	// ended by itself just before, as the health check found it gone
	if sessionStatus := session.GetStatus(); (!sessionStatus.IsAlive() || sessionStatus == models.SessionStatusStopping) && !failedHealthcheck {
		return
	}
	session.LogWarn([]byte(fmt.Sprintf("Background command (pid %d) exited by itself: %s", process.PID, status)))
	if status.Failed() {
		ce.keepExit(session, process, status, models.BackgroundExitExited, crash, nil)
	}
}

// exitLines is how many lines of a background process that went wrong are kept (logs.exit_lines,
// its default when not set), 0: none
func exitLines(session *models.Session) int {
	count := session.GetConfiguration().Logs.ExitLines
	if count == 0 {
		return models.DefaultLogsExitLines
	}
	return max(count, 0)
}

// keepExit keeps how a background process went wrong, with the last lines of its output
// (logs.exit_lines; the beginning of its crash too, when crash read one further back) and what
// ran in its group when Polo stopped it (processes), in polo.db until logs.exit_retention days
// have passed; some of the lines go to Polo's log too: from where it crashed, else the last
func (ce *sessionCommandExecutionImpl) keepExit(session *models.Session, process models.BackgroundProcess, status execution.ExitStatus, reason string, crash *execution.CrashWatch, processes []string) {
	count, retention := exitLines(session), session.GetConfiguration().Logs.ExitRetention
	if retention <= 0 {
		retention = models.DefaultLogsExitRetention
	}
	if count == 0 || ce.exits == nil {
		return
	}
	lines, crashed := crash.Kept(execution.Tail(process.Log, count), count)
	if lines == nil {
		lines = []string{}
	}
	now := time.Now()
	session.RLock()
	exit := &models.BackgroundExit{
		ID:          uuid.NewString(),
		Application: session.ApplicationName,
		Session:     session.UUID,
		Checkout:    session.Checkout,
		Commit:      session.CommitID,
		PID:         process.PID,
		Command:     utils.RedactSecrets(process.Command),
		Reason:      reason,
		Status:      status.String(),
		Signal:      status.Signal,
		At:          now,
		ExpiresAt:   now.AddDate(0, 0, retention),
		Lines:       lines,
		Processes:   processes,
	}
	session.RUnlock()
	if status.Known {
		code := status.Code
		exit.Code = &code
	}
	if err := ce.exits.Save(exit); err != nil {
		session.LogError([]byte(fmt.Sprintf("Could not keep the last lines of the background command (pid %d): %s", process.PID, err)))
		return
	}
	kept := fmt.Sprintf("%d lines of its output are kept", len(lines))
	if len(lines) == 0 {
		kept = "It printed nothing: how it ended is kept"
	}
	session.LogWarn([]byte(fmt.Sprintf("%s until %s: GET /_polo_/api/exits/%s", kept, exit.ExpiresAt.Format(time.DateOnly), exit.ID)))
	shown := lines[max(0, len(lines)-exitLinesInLog):]
	if crashed >= 0 {
		shown = lines[crashed:min(len(lines), crashed+exitLinesInLog)]
	}
	tag := session.LogTag()
	for _, line := range shown {
		ce.log.Warnf("[%s] | %s", tag, line)
	}
}

func (ce *sessionCommandExecutionImpl) ResumeBackground(session *models.Session) {
	for _, process := range session.GetBackgroundProcesses() {
		if !execution.ProcessTreeAlive(process.PID) {
			// It ended while Polo was stopped: its shell wrote how, its file has its last lines
			status := execution.ReadExitStatus(execution.StatusPath(process.Log))
			session.LogWarn([]byte(fmt.Sprintf("Background command (pid %d) is not running anymore: %s", process.PID, status)))
			if status.Failed() {
				ce.keepExit(session, process, status, models.BackgroundExitExited, nil, nil)
			}
			continue
		}
		// What it printed while Polo was down is in the file: follow from its end
		var offset int64
		if info, err := os.Stat(process.Log); err == nil {
			offset = info.Size()
		}
		ce.startFollowing(session, &models.Command{}, process, offset, nil)
	}
}

// StopBackground stops them in the reverse order of their start, each once the one started after
// it is gone: a server goes before the database it started after, and drains with it (a database
// that waits for its clients to leave, as Postgres's smart shutdown does, then stops at once).
// Their followers then get to the end of their output (and tell how those already gone ended),
// and their files go
func (ce *sessionCommandExecutionImpl) StopBackground(session *models.Session) {
	processes := session.TakeBackgroundProcesses()
	for i := len(processes) - 1; i >= 0; i-- {
		process := processes[i]
		if execution.ProcessTreeAlive(process.PID) {
			session.LogInfo([]byte(fmt.Sprintf("Stopping background command (pid %d)", process.PID)))
			// The health check gave up on it: what it was doing (still compiling, say) is kept
			// with its end (keepExit)
			var running []string
			if session.GetKillReason() == models.KillReasonHealthcheckFailed {
				running = groupCommands(process)
				for _, line := range running {
					session.LogWarn([]byte("Running when stopped: " + line))
				}
			}
			ce.stopping.Store(process.Log, running)
			execution.KillProcessTree(process.PID, backgroundStopGrace)
		}
	}
	deadline := time.After(followerWait)
	for _, process := range processes {
		if done, ok := ce.followers.Load(process.Log); ok {
			select {
			case <-done.(chan struct{}):
			case <-deadline:
			}
		}
	}
	if _, cancel, ok := session.Context.TryGet(models.SessionBackgroundContextKey); ok {
		cancel()
		session.Context.Del(models.SessionBackgroundContextKey)
	}
	for _, process := range processes {
		ce.stopping.Delete(process.Log)
		removeOutputFiles(process.Log)
	}
}

// groupCommands describes what runs in the process group of a background process (pid, how long
// it has run, CPU time, command line, secrets in URLs masked), Polo's shell around it left out
func groupCommands(process models.BackgroundProcess) []string {
	var lines []string
	for _, member := range execution.GroupProcesses(process.PID) {
		if member.PID == process.PID && strings.Contains(member.Command, backgroundWrapper) {
			continue
		}
		member.Command = utils.RedactSecrets(member.Command)
		lines = append(lines, member.String())
		if len(lines) == maxGroupCommands {
			break
		}
	}
	return lines
}

// maxGroupCommands is how many processes of a group groupCommands describes at most
const maxGroupCommands = 20

// sweepAge is how long the files of a background process no alive session has are left alone:
// one being started has its files before its session lists it
const sweepAge = time.Hour

// SweepBackgroundOutputs removes the files of the background processes of the sessions not alive
// any more (named after their UUID), untouched for sweepAge: those StopBackground could not
// remove (Polo stopped in between, or crashed). It returns how many it removed
func SweepBackgroundOutputs(sessionsFolder string, alive map[string]bool, now time.Time) int {
	folders, err := filepath.Glob(filepath.Join(sessionsFolder, "*", ".polo-background"))
	if err != nil {
		return 0
	}
	removed := 0
	for _, folder := range folders {
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || (len(name) >= 36 && alive[name[:36]]) {
				continue
			}
			info, err := entry.Info()
			if err != nil || now.Sub(info.ModTime()) < sweepAge {
				continue
			}
			if os.Remove(filepath.Join(folder, name)) == nil {
				removed++
			}
		}
	}
	return removed
}
