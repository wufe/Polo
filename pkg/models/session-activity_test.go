package models

import (
	"sync"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

func activitySession(uuid string, commit string) *Session {
	session := newSession(&Session{UUID: uuid, ApplicationName: "verve", Checkout: "main"},
		func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard(), false)
	session.CommitID = commit
	session.Commit.Message = "Commit " + commit
	return session
}

// The helper of a session says what the session replacing it does: the new commit of its branch
// builds, starts, waits for a switch, stops it first, serves or fails
func TestTheActivityOfTheSessionReplacingAnother(t *testing.T) {
	now := time.Now()
	t.Run("nothing replaces it", func(t *testing.T) {
		old := activitySession("old", "1111111")
		if a := MapSessionActivity(old, old, now); a != nil {
			t.Fatalf("activity = %+v", a)
		}
		// Another session of the branch that does not replace it (overlap, asked for)
		other := activitySession("other", "2222222")
		if a := MapSessionActivity(old, other, now); a != nil {
			t.Fatalf("activity of a session that does not replace it = %+v", a)
		}
	})
	t.Run("building, then starting", func(t *testing.T) {
		old, next := activitySession("old", "1111111"), activitySession("next", "2222222")
		next.SetReplaces([]*Session{old})
		next.GetEventBus().PublishEvent(SessionEventTypeCommandsExecutionStarted, next)
		next.NoteStep(1, 2, "FOO=1 tools/dev/build.sh --secret-flag")
		a := MapSessionActivity(old, next, now.Add(42*time.Second))
		if a == nil || a.Kind != ActivityBuilding || a.CommitID != "2222222" || a.Session != "next" ||
			a.Step != 1 || a.Steps != 2 || a.Command != "build.sh" || a.Seconds < 41 || a.CommitMessage != "Commit 2222222" {
			t.Fatalf("building: %+v", a)
		}
		next.GetEventBus().PublishEvent(SessionEventTypeHealthcheckStarted, next)
		if a := MapSessionActivity(old, next, now); a == nil || a.Kind != ActivityStarting || a.Command != "" {
			t.Fatalf("starting: %+v", a)
		}
	})
	t.Run("switching, then live", func(t *testing.T) {
		old, next := activitySession("old", "1111111"), activitySession("next", "2222222")
		next.SetReplaces([]*Session{old})
		// recycle.replace: stop_first stops it right before the new one serves
		old.SetReplacedBy(next)
		old.SetStatus(SessionStatusStopping)
		if a := MapSessionActivity(old, nil, now); a == nil || a.Kind != ActivitySwitching {
			t.Fatalf("switching: %+v", a)
		}
		next.SetStatus(SessionStatusStarted)
		if a := MapSessionActivity(old, next, now); a == nil || a.Kind != ActivityLive {
			t.Fatalf("live: %+v", a)
		}
	})
	t.Run("waiting for a switch", func(t *testing.T) {
		old, next := activitySession("old", "1111111"), activitySession("next", "2222222")
		next.Hold([]*Session{old})
		if a := MapSessionActivity(old, nil, now); a == nil || a.Kind != ActivityWaiting || a.Session != "next" {
			t.Fatalf("waiting: %+v", a)
		}
	})
	t.Run("failed, not stopped", func(t *testing.T) {
		old, next := activitySession("old", "1111111"), activitySession("next", "2222222")
		next.SetReplaces([]*Session{old})
		next.SetKillReason(KillReasonBuildFailed)
		next.SetStatus(SessionStatusStartFailed)
		if a := MapSessionActivity(old, next, now); a == nil || a.Kind != ActivityFailed {
			t.Fatalf("failed: %+v", a)
		}
		next.SetKillReason(KillReasonStopped)
		if a := MapSessionActivity(old, next, now); a != nil {
			t.Fatalf("a replacement somebody stopped did not fail: %+v", a)
		}
	})
	t.Run("a new attempt starts from the beginning", func(t *testing.T) {
		next := activitySession("next", "2222222")
		next.GetEventBus().PublishEvent(SessionEventTypeHealthcheckStarted, next)
		next.NoteStep(2, 2, "serve.sh")
		retried := newSession(next, func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard(), false)
		if event, step, _, command := retried.Progress(); event != "" || step != 0 || command != "" {
			t.Fatalf("progress kept across attempts: %s %d %s", event, step, command)
		}
	})
}

func TestHelperActivityValues(t *testing.T) {
	warnings := []string{}
	warn := func(format string, args ...interface{}) { warnings = append(warnings, format) }
	for _, value := range []HelperActivity{"", HelperActivityOff, HelperActivityRing, HelperActivityExpand} {
		if got := normalizeHelperActivity(value, "helper", warn); got != value {
			t.Errorf("%q became %q", value, got)
		}
	}
	if got := normalizeHelperActivity("sparkle", "helper", warn); got != "" || len(warnings) != 1 {
		t.Fatalf("an unknown value: %q, warnings %v", got, warnings)
	}
	if HelperActivity("").Mode() != HelperActivityOff || HelperActivityRing.Mode() != HelperActivityRing {
		t.Fatal("modes")
	}
}
