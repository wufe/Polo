package models

import (
	"time"

	"github.com/wufe/polo/pkg/models/output"
)

// What the session replacing another does, as its helper says it (output.SessionActivity)
const (
	ActivityBuilding  = "building"
	ActivityStarting  = "starting"
	ActivitySwitching = "switching"
	ActivityWaiting   = "waiting"
	ActivityLive      = "live"
	ActivityFailed    = "failed"
)

// MapSessionActivity says what the session replacing session does, for the helper of session:
// the one it was replaced by, the one held to replace it, else last (the newest session of its
// checkout: a new commit of a watched branch) when it replaces session. Nil when nothing does.
func MapSessionActivity(session *Session, last *Session, now time.Time) *output.SessionActivity {
	replacedBy := session.GetReplacedBy()
	replacement := replacedBy
	if replacement == nil {
		replacement = session.GetHeldBy()
	}
	if replacement == nil && last != nil && last != session && last.replacesSession(session) {
		replacement = last
	}
	if replacement == nil || replacement == session {
		return nil
	}
	activity := &output.SessionActivity{}
	switch status := replacement.GetStatus(); {
	case replacement.IsHeld():
		activity.Kind = ActivityWaiting
	case status == SessionStatusStarting:
		event, step, steps, command := replacement.Progress()
		switch {
		case replacedBy == replacement:
			// This one stops (recycle.replace: stop_first), or has stopped, so that it serves
			activity.Kind = ActivitySwitching
		case event == SessionEventTypeHealthcheckStarted || event == SessionEventTypeHealthcheckSucceded ||
			event == SessionEventTypeWarmupStarted || event == SessionEventTypeConfirmed:
			activity.Kind = ActivityStarting
		default:
			activity.Kind = ActivityBuilding
			activity.Step, activity.Steps, activity.Command = step, steps, command
		}
	case status == SessionStatusStarted || status == SessionStatusDegraded:
		if replacedBy != replacement {
			return nil
		}
		activity.Kind = ActivityLive
	case status == SessionStatusStartFailed:
		// Stopped by somebody, it did not fail
		if replacement.GetKillReason() == KillReasonStopped {
			return nil
		}
		activity.Kind = ActivityFailed
	default:
		return nil
	}
	replacement.RLock()
	activity.Session = replacement.UUID
	activity.CommitID = replacement.CommitID
	activity.CommitMessage = replacement.Commit.Message
	activity.Seconds = int(now.Sub(replacement.createdAt).Seconds())
	replacement.RUnlock()
	if activity.Seconds < 0 {
		activity.Seconds = 0
	}
	return activity
}

// replacesSession tells whether session replaces replaced once it serves
func (session *Session) replacesSession(replaced *Session) bool {
	for _, s := range session.GetReplaces() {
		if s == replaced {
			return true
		}
	}
	return false
}
