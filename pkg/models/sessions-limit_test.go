package models

import (
	"strings"
	"testing"
)

func TestSessionsOverLimit(t *testing.T) {
	applications := []ApplicationConfiguration{{Name: "ibis", MaxConcurrentSessions: 1}, {Name: "portfolio", MaxConcurrentSessions: 3}, {Name: "viz", MaxConcurrentSessions: 2}}
	if warning := SessionsOverLimit(6, applications); warning != "" {
		t.Fatalf("6 sessions fit in 6: %q", warning)
	}
	warning := SessionsOverLimit(5, applications)
	if !strings.Contains(warning, "may run 6 sessions together (max_concurrent_sessions: portfolio 3, viz 2, ibis 1), more than global.max_concurrent_sessions (5)") {
		t.Fatalf("warning = %q", warning)
	}
	if applications[0].Name != "ibis" {
		t.Fatal("the applications were sorted in place")
	}
	if warning := SessionsOverLimit(0, applications); warning != "" {
		t.Fatalf("no limit: %q", warning)
	}
}

func TestSessionsLimit(t *testing.T) {
	limit := NewSessionsLimit(8)
	if before := limit.Set(14); before != 8 || limit.Get() != 14 {
		t.Fatalf("Set = %d, Get = %d", before, limit.Get())
	}
}
