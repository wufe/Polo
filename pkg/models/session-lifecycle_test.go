package models

import "testing"

func TestSessionTransitions(t *testing.T) {
	allowed := [][2]SessionStatus{
		{"", SessionStatusStarting},
		{SessionStatusStarting, SessionStatusStarted},
		{SessionStatusStarting, SessionStatusStartFailed},
		{SessionStatusStarting, SessionStatusStopping},
		{SessionStatusStarted, SessionStatusDegraded},
		{SessionStatusDegraded, SessionStatusStarted},
		{SessionStatusStarted, SessionStatusStopping},
		{SessionStatusStopping, SessionStatusStopped},
		{SessionStatusStopping, SessionStatusStopFailed},
		{SessionStatusStopped, SessionStatusStarting},
		{SessionStatusStartFailed, SessionStatusStarting},
		{SessionStatusStarted, SessionStatusStarted},
	}
	for _, transition := range allowed {
		if !IsSessionTransitionAllowed(transition[0], transition[1]) {
			t.Errorf("%q -> %q should be allowed", transition[0], transition[1])
		}
	}
	forbidden := [][2]SessionStatus{
		{SessionStatusStarting, SessionStatusDegraded},
		{SessionStatusStopped, SessionStatusStarted},
		{SessionStatusStopping, SessionStatusStarted},
		{SessionStatusStarted, SessionStatusStopped},
		{SessionStatusStopFailed, SessionStatusStopped},
	}
	for _, transition := range forbidden {
		if IsSessionTransitionAllowed(transition[0], transition[1]) {
			t.Errorf("%q -> %q should not be allowed", transition[0], transition[1])
		}
	}
}

// Every status but the transient ones can be reached, and every status can be left
func TestSessionTransitionsCoverEveryStatus(t *testing.T) {
	statuses := []SessionStatus{SessionStatusStarting, SessionStatusStarted, SessionStatusDegraded,
		SessionStatusStopping, SessionStatusStopped, SessionStatusStartFailed, SessionStatusStopFailed}
	reached := map[SessionStatus]bool{}
	for _, targets := range sessionTransitions {
		for _, target := range targets {
			reached[target] = true
		}
	}
	for _, status := range statuses {
		if !reached[status] {
			t.Errorf("no transition leads to %q", status)
		}
		if len(sessionTransitions[status]) == 0 {
			t.Errorf("no transition leaves %q", status)
		}
	}
}

func TestSessionStatusIsAliveAndKillReasons(t *testing.T) {
	alive := map[SessionStatus]bool{
		SessionStatusStarting: true, SessionStatusStarted: true, SessionStatusDegraded: true,
		SessionStatusStopping: false, SessionStatusStopped: false, SessionStatusStartFailed: false, SessionStatusStopFailed: false,
	}
	for status, want := range alive {
		if status.IsAlive() != want {
			t.Errorf("%q.IsAlive() = %v", status, !want)
		}
	}
	prevents := map[KillReason]bool{
		KillReasonStopped: true, KillReasonBuildFailed: true,
		KillReasonHealthcheckFailed: false, KillReasonReplaced: false, KillReasonNone: false,
	}
	for reason, want := range prevents {
		if reason.PreventsRebuild() != want {
			t.Errorf("%q.PreventsRebuild() = %v", reason, !want)
		}
	}
}
