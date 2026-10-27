package background

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/runtime"
	"github.com/wufe/polo/pkg/utils"
)

// recordingCommands records the commands it runs
type recordingCommands struct {
	calls *[]string
}

func (c recordingCommands) ExecCommand(ctx context.Context, command *models.Command, session *models.Session) error {
	*c.calls = append(*c.calls, command.Command)
	return nil
}
func (c recordingCommands) ResumeBackground(session *models.Session) {}
func (c recordingCommands) StopBackground(session *models.Session)   {}

func testSession(t *testing.T, uuid string) *models.Session {
	t.Helper()
	mutexBuilder := func() utils.RWLocker { return &sync.RWMutex{} }
	logger := logging.Discard()
	conf := models.BuildApplicationConfiguration("app").
		WithRemote("https://example.com/repo.git").
		WithStartCommand("true").
		WithStopCommand("true")
	application, err := models.NewApplicationBuilder(mutexBuilder, logger).Build(conf, "app.yml")
	if err != nil {
		t.Fatal(err)
	}
	return models.NewSessionBuilder(mutexBuilder, logger, &models.RootConfiguration{}).
		Build(&models.Session{UUID: uuid, Application: application, Checkout: "main", Status: models.SessionStatusStarting})
}

func TestBeforeServingRunsRightBeforeTheServer(t *testing.T) {
	cases := []struct {
		name     string
		commands []models.Command
		want     string
	}{
		{"fire_and_forget", []models.Command{{Command: "build"}, {Command: "server", FireAndForget: true}}, "build serving server"},
		{"start_healthchecking", []models.Command{{Command: "build"}, {Command: "docker run -d", StartHealthchecking: true}, {Command: "after"}},
			"build serving docker run -d after"},
		{"neither: before everything", []models.Command{{Command: "build"}, {Command: "server"}}, "serving build server"},
	}
	for _, c := range cases {
		calls := []string{}
		hooks := runtime.StartHooks{BeforeServing: func() error {
			calls = append(calls, "serving")
			return nil
		}}
		if err := runCommands(context.Background(), recordingCommands{&calls}, testSession(t, "u1"), c.commands, hooks); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(calls, " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	// Its error stops the start
	calls := []string{}
	failure := errors.New("cannot stop the old one")
	hooks := runtime.StartHooks{BeforeServing: func() error { return failure }}
	err := runCommands(context.Background(), recordingCommands{&calls}, testSession(t, "u1"),
		[]models.Command{{Command: "build"}, {Command: "server", FireAndForget: true}}, hooks)
	if err != failure || strings.Join(calls, " ") != "build" {
		t.Fatalf("error %v, calls %v", err, calls)
	}
}

func TestStopReplacedWaitsForTheOldSession(t *testing.T) {
	mediator := NewMediator(queues.NewSessionBuild(), queues.NewSessionDestroy(), queues.NewSessionFilesystem(),
		queues.NewSessionCleanup(), queues.NewSessionStart(), queues.NewSessionHealthCheck(),
		queues.NewApplicationInit(), queues.NewApplicationFetch())
	worker := &SessionBuildWorker{mediator: mediator}

	// A destroy worker that takes a while; the second stop fails (no callback then)
	go func() {
		for i := 0; ; i++ {
			input := <-mediator.DestroySession.Chan
			input.Session.SetStatus(models.SessionStatusStopping)
			time.Sleep(300 * time.Millisecond)
			if i == 0 {
				input.Session.SetStatus(models.SessionStatusStopped)
				input.Callback(input.Session)
			} else {
				input.Session.SetStatus(models.SessionStatusStopFailed)
			}
		}
	}()

	for _, want := range []models.SessionStatus{models.SessionStatusStopped, models.SessionStatusStopFailed} {
		old := testSession(t, "00000000-0000-0000-0000-00000000000a")
		old.SetStatus(models.SessionStatusStarted)
		replacement := testSession(t, "00000000-0000-0000-0000-00000000000b")
		replacement.SetReplaces([]*models.Session{old})

		started := time.Now()
		if err := worker.stopReplaced(context.Background(), replacement); err != nil {
			t.Fatal(err)
		}
		if time.Since(started) < 300*time.Millisecond || old.GetStatus() != want {
			t.Fatalf("returned after %s with the old session %s", time.Since(started), old.GetStatus())
		}
		if old.GetReplacedBy() != replacement || old.GetKillReason() != models.KillReasonReplaced {
			t.Fatalf("replaced by %v, kill reason %s", old.GetReplacedBy(), old.GetKillReason())
		}
	}

	// A session that is not alive any more is left alone; a cancelled build stops waiting
	gone := testSession(t, "00000000-0000-0000-0000-00000000000c")
	gone.SetStatus(models.SessionStatusStopped)
	replacement := testSession(t, "00000000-0000-0000-0000-00000000000d")
	replacement.SetReplaces([]*models.Session{gone})
	if err := worker.stopReplaced(context.Background(), replacement); err != nil || gone.GetReplacedBy() != nil {
		t.Fatalf("stopping a stopped session: %v", err)
	}
	stuck := testSession(t, "00000000-0000-0000-0000-00000000000e")
	stuck.SetStatus(models.SessionStatusStarted)
	replacement.SetReplaces([]*models.Session{stuck})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := worker.stopReplaced(ctx, replacement); err == nil {
		t.Fatal("waited past the end of the build")
	}
}

// Sessions of a commit checked out with other paths never share a folder
func TestCommitFolderName(t *testing.T) {
	commit := "817ee899231baa10d5f6036bcbf9602f336273c8"
	if got := commitFolderName(commit, nil); got != commit {
		t.Fatalf("without paths: %s", got)
	}
	web := commitFolderName(commit, []string{"apps/web"})
	both := commitFolderName(commit, []string{"apps/web", "packages/ui"})
	if len(web) != len(commit)+9 || web[:len(commit)+1] != commit+"-" || web == both {
		t.Fatalf("with paths: %s, %s", web, both)
	}
	if again := commitFolderName(commit, []string{"apps/web"}); again != web {
		t.Fatalf("the same paths gave %s and %s", web, again)
	}
}
