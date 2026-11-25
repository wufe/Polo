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
	"time"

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
}

func NewSessionCommandExecution(
	portRetriever net.PortRetriever,
	commandRunner execution.CommandRunner,
	configuration *models.RootConfiguration,
	applications *storage.Application,
	log logging.Logger,
) SessionCommandExecution {
	return &sessionCommandExecutionImpl{
		portRetriever: portRetriever,
		commandRunner: commandRunner,
		applications:  applications,
		configuration: configuration,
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

// followGrace is how long the output of a background process takes to reach the logs
const followGrace = time.Second

// backgroundStopGrace is how long a background process gets to exit before being killed
const backgroundStopGrace = 5 * time.Second

// startBackground starts a fire_and_forget command and leaves it running: its output keeps
// going to the session logs, and it gets stopped with the session
func (ce *sessionCommandExecutionImpl) startBackground(command *models.Command, session *models.Session, builtCommand string) error {
	// Next to the session folders, not inside: the checkout stays clean
	logFolder := filepath.Join(filepath.Dir(session.Folder), ".polo-background")
	if err := os.MkdirAll(logFolder, 0755); err != nil {
		return fmt.Errorf("could not create the folder of the background logs: %w", err)
	}
	logPath := filepath.Join(logFolder, fmt.Sprintf("%s-%d.log", session.UUID, len(session.GetBackgroundProcesses())))

	cmd := ParseCommandContext(context.Background(), builtCommand)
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

	go ce.follow(session, command, process, 0, exited)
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

// follow writes the output of a background process into the session logs until it exits
// (exited, nil after a restart: then its process group gets checked) or the session stops it
func (ce *sessionCommandExecutionImpl) follow(session *models.Session, command *models.Command, process models.BackgroundProcess, offset int64, exited <-chan error) {
	ctx, stop := context.WithCancel(backgroundContext(session))
	defer stop()

	go func() {
		if exited != nil {
			select {
			case err := <-exited:
				ce.reportExit(session, process, err)
			case <-ctx.Done():
				return
			}
		} else {
			for execution.ProcessTreeAlive(process.PID) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
			ce.reportExit(session, process, nil)
		}
		stop()
	}()

	advanced := ce.configuration.Global.FeaturesPreview.AdvancedTerminalOutput
	lines := execution.NewLineWriter(func(line string) {
		if !advanced {
			session.LogApplicationOutput([]byte(line))
		}
		parseSessionCommandOuput(session, command, line)
	})
	execution.Follow(ctx, process.Log, offset, func(chunk []byte) {
		if advanced {
			session.GetTTYOutput().Write(chunk)
		}
		lines.Write(chunk)
	})
	lines.Flush()
}

func (ce *sessionCommandExecutionImpl) reportExit(session *models.Session, process models.BackgroundProcess, err error) {
	// Stopped with the session: nothing to report
	if !session.GetStatus().IsAlive() || session.GetStatus() == models.SessionStatusStopping {
		return
	}
	if err != nil {
		session.LogWarn([]byte(fmt.Sprintf("Background command (pid %d) exited: %s", process.PID, err)))
	} else {
		session.LogWarn([]byte(fmt.Sprintf("Background command (pid %d) exited", process.PID)))
	}
}

func (ce *sessionCommandExecutionImpl) ResumeBackground(session *models.Session) {
	for _, process := range session.GetBackgroundProcesses() {
		if !execution.ProcessTreeAlive(process.PID) {
			session.LogWarn([]byte(fmt.Sprintf("Background command (pid %d) is not running anymore", process.PID)))
			continue
		}
		// What it printed while Polo was down is in the file: follow from its end
		var offset int64
		if info, err := os.Stat(process.Log); err == nil {
			offset = info.Size()
		}
		go ce.follow(session, &models.Command{}, process, offset, nil)
	}
}

// StopBackground stops them in the reverse order of their start, each once the one started after
// it is gone: a server goes before the database it started after, and drains with it (a database
// that waits for its clients to leave, as Postgres's smart shutdown does, then stops at once)
func (ce *sessionCommandExecutionImpl) StopBackground(session *models.Session) {
	processes := session.TakeBackgroundProcesses()
	for i := len(processes) - 1; i >= 0; i-- {
		process := processes[i]
		if execution.ProcessTreeAlive(process.PID) {
			session.LogInfo([]byte(fmt.Sprintf("Stopping background command (pid %d)", process.PID)))
			execution.KillProcessTree(process.PID, backgroundStopGrace)
		}
		// Removed once its reader got to the end
		time.AfterFunc(2*followGrace, func() { os.Remove(process.Log) })
	}
	if _, cancel, ok := session.Context.TryGet(models.SessionBackgroundContextKey); ok {
		cancel()
		session.Context.Del(models.SessionBackgroundContextKey)
	}
}
