package auth

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/models"
)

func TestFailedSignInsWaitLongerAndLonger(t *testing.T) {
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	l := newLimiter()
	l.now = func() time.Time { return now }
	fail := func(times int, address string, name string) {
		for range times {
			l.failed(address, name)
		}
	}
	fail(4, "10.0.0.1", "simone")
	if wait := l.wait("10.0.0.1", "simone"); wait != 0 {
		t.Fatalf("after 4 failures: %s", wait)
	}
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		fail(1, "10.0.0.1", "Simone")
		if wait := l.wait("10.0.0.1", "simone"); wait != want {
			t.Fatalf("wait %s, want %s", wait, want)
		}
	}
	// Another address, another name: free
	if l.wait("10.0.0.2", "simone") != 0 || l.wait("10.0.0.1", "bob") != 0 {
		t.Fatal("the wait spread")
	}
	// Doubling stops at maxWait
	fail(20, "10.0.0.3", "x")
	if wait := l.wait("10.0.0.3", "x"); wait != maxWait {
		t.Fatalf("after many failures: %s", wait)
	}
	// Twenty failures of any names from an address: the address waits
	for i := range failuresPerAddress {
		fail(1, "10.0.0.4", string(rune('a'+i)))
	}
	if wait := l.wait("10.0.0.4", "somebody else"); wait != maxWait {
		t.Fatalf("an address of many failures: %s", wait)
	}
	// A success forgets the failures of its name
	l.succeeded("10.0.0.1", "simone")
	if l.wait("10.0.0.1", "simone") != 0 {
		t.Fatal("still waiting after a success")
	}
	// The counts start again after a quiet window
	fail(4, "10.0.0.5", "y")
	now = now.Add(failureWindow + time.Minute)
	fail(1, "10.0.0.5", "y")
	if l.wait("10.0.0.5", "y") != 0 {
		t.Fatal("old failures counted")
	}
}

func TestTooManySignInsAreRefusedBeforeTheirPasswordIsChecked(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{})
	a.Users().Create("simone", testPassword, Admin)
	for range failuresFree {
		a.post("/_polo_/auth/password", url.Values{"name": {"simone"}, "password": {"wrong password!"}})
	}
	w := a.post("/_polo_/auth/password", url.Values{"name": {"simone"}, "password": {testPassword}})
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("after %d failures: %d %v", failuresFree, w.Code, w.Header())
	}
	// Somewhere else, the name signs in
	a.WithClientAddress(func(r *http.Request) string { return "203.0.113.9" })
	if w := a.post("/_polo_/auth/password", url.Values{"name": {"simone"}, "password": {testPassword}}); w.Code != http.StatusOK {
		t.Fatalf("from another address: %d %s", w.Code, w.Body)
	}
}
