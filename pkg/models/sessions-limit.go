package models

import (
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
)

// SessionsLimit is global.max_concurrent_sessions as Polo applies it: the alive sessions of all
// the applications together. Polo reads the files again while it runs (watchConfiguration), and
// takes a change of it at once: the rest of global waits for a restart
type SessionsLimit struct {
	value atomic.Int64
}

// NewSessionsLimit is a limit of that many sessions
func NewSessionsLimit(limit int) *SessionsLimit {
	l := &SessionsLimit{}
	l.value.Store(int64(limit))
	return l
}

// Get is the limit of now
func (l *SessionsLimit) Get() int {
	return int(l.value.Load())
}

// Set changes the limit, and tells what it was
func (l *SessionsLimit) Set(limit int) int {
	return int(l.value.Swap(int64(limit)))
}

// SessionsOverLimit is the warning for applications whose own max_concurrent_sessions add up to
// more than limit, the global one: past it a new session fails, though its application has room
// ("" when they fit)
func SessionsOverLimit(limit int, applications []ApplicationConfiguration) string {
	total := 0
	parts := []string{}
	sorted := append([]ApplicationConfiguration{}, applications...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].MaxConcurrentSessions > sorted[j].MaxConcurrentSessions })
	for _, application := range sorted {
		total += application.MaxConcurrentSessions
		parts = append(parts, fmt.Sprintf("%s %d", application.Name, application.MaxConcurrentSessions))
	}
	if limit <= 0 || total <= limit {
		return ""
	}
	return fmt.Sprintf("the applications may run %d sessions together (max_concurrent_sessions: %s), more than global.max_concurrent_sessions (%d): "+
		"past %d alive sessions a new one fails, though its application has room", total, strings.Join(parts, ", "), limit, limit)
}
