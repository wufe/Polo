package models

import "time"

// The reasons a background process ends without Polo stopping the session normally
const (
	// BackgroundExitExited: it ended by itself
	BackgroundExitExited = "exited"
	// BackgroundExitHealthcheckFailed: Polo stopped it, the session's health check having failed
	BackgroundExitHealthcheckFailed = "healthcheck_failed"
)

// BackgroundExit is the end of a command left running for a session (fire_and_forget) that went
// wrong: it ended by itself with a status other than 0 (or one Polo could not learn), or Polo
// stopped it because the session failed its health check. Polo keeps its last lines
// (logs.exit_lines) in polo.db for logs.exit_retention days, after the session and its logs are
// gone (see background/session-command-execution.go, keepExit)
type BackgroundExit struct {
	ID          string `json:"id"`
	Application string `json:"application"`
	Session     string `json:"session"`
	Checkout    string `json:"checkout"`
	Commit      string `json:"commit"`
	PID         int    `json:"pid"`
	// Command is its command line, secrets in URLs masked
	Command string `json:"command"`
	// Reason is BackgroundExitExited or BackgroundExitHealthcheckFailed
	Reason string `json:"reason"`
	// Status is how it ended, as Polo writes it in its log (exit status 2, exit status 137
	// (SIGKILL), killed by SIGTERM, exit status unknown); Code (when known, -1: a signal ended it)
	// and Signal are its parts
	Status    string    `json:"status"`
	Code      *int      `json:"code,omitempty"`
	Signal    string    `json:"signal,omitempty"`
	At        time.Time `json:"at"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Lines are the last lines of its output, as printed (colours included), oldest first. When it
	// printed the beginning of a Go crash further back (panic:, fatal error:, SIGABRT: abort…),
	// a quarter of them are before it, a quarter from it, then a line saying how many were left
	// out, and the last ones
	Lines []string `json:"lines"`
	// Processes are what ran in its process group when Polo stopped it, the health check having
	// failed ("pid 123, up 01:00, cpu 0:42.11: go run ."): still compiling, waiting on a lock…
	// Unix only
	Processes []string `json:"processes,omitempty"`
}
