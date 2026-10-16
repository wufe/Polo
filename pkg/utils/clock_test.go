package utils

import (
	"testing"
	"time"
)

func TestFakeClock(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := NewFakeClock(start)
	short := clock.After(time.Second)
	long := clock.After(time.Minute)
	if clock.Waiters() != 2 {
		t.Fatalf("waiters = %d", clock.Waiters())
	}
	clock.Advance(500 * time.Millisecond)
	select {
	case <-short:
		t.Fatal("fired too early")
	default:
	}
	clock.Advance(500 * time.Millisecond)
	if got := <-short; !got.Equal(start.Add(time.Second)) {
		t.Fatalf("fired at %s", got)
	}
	if clock.Waiters() != 1 {
		t.Fatalf("waiters = %d", clock.Waiters())
	}
	clock.Advance(time.Hour)
	<-long
	if now := clock.Now(); !now.Equal(start.Add(time.Hour + time.Second)) {
		t.Fatalf("now = %s", now)
	}
	select {
	case <-clock.After(0):
	default:
		t.Fatal("After(0) did not fire")
	}
}
