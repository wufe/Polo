package models

// sessionTransitions lists, for each status, the statuses a session may move to.
// It describes what the workers do; SetStatus reports any other transition.
//
//	starting ──▶ started ◀──▶ degraded
//	   │            │            │
//	   │            └─▶ stopping ◀┘
//	   │                 │   │
//	   ▼                 ▼   ▼
//	start_failed      stopped  stop_failed
//	   └──────────────┴───┴──────────▶ starting (a retried build reuses the session)
var sessionTransitions = map[SessionStatus][]SessionStatus{
	// A new session, or a session restored from the database (it is health-checked again)
	"":                       {SessionStatusStarting},
	SessionStatusStarting:    {SessionStatusStarted, SessionStatusStopping, SessionStatusStartFailed},
	SessionStatusStarted:     {SessionStatusDegraded, SessionStatusStopping},
	SessionStatusDegraded:    {SessionStatusStarted, SessionStatusStopping},
	SessionStatusStopping:    {SessionStatusStopped, SessionStatusStopFailed, SessionStatusStartFailed},
	SessionStatusStartFailed: {SessionStatusStarting, SessionStatusStopped},
	SessionStatusStopped:     {SessionStatusStarting, SessionStatusStartFailed},
	SessionStatusStopFailed:  {SessionStatusStarting},
}

// IsSessionTransitionAllowed tells whether a session may go from one status to the other.
// Staying in the same status is always allowed.
//
// Destroying a session while it builds produces two clean-ups (one from the build
// being aborted, one from the destruction): stopping → start_failed and
// start_failed ↔ stopped come from there.
func IsSessionTransitionAllowed(from SessionStatus, to SessionStatus) bool {
	if from == to {
		return true
	}
	for _, allowed := range sessionTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}
