package auth

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Failed sign-ins slow down whoever sends them. After failuresFree failures of a name from an
// address, each one more makes that address wait twice as long before trying that name again,
// from a second up to maxWait; after failuresPerAddress failures of any names from an address,
// the address waits maxWait. A success forgets the failures of its name from its address.
// Nothing locks an account from every address: anybody could then lock the admin out. The
// counts live in memory, at most maxCounted of them: a restart forgets them.
const (
	failuresFree       = 5
	failuresPerAddress = 20
	failureWindow      = 15 * time.Minute
	maxWait            = 15 * time.Minute
	maxCounted         = 10000
)

type failures struct {
	count int
	last  time.Time
	until time.Time
}

type limiter struct {
	mutex sync.Mutex
	now   func() time.Time
	byKey map[string]*failures
}

func newLimiter() *limiter {
	return &limiter{now: time.Now, byKey: map[string]*failures{}}
}

func pairKey(address string, name string) string {
	return address + "\x00" + strings.ToLower(name)
}

// wait is how long the address waits before it may try the name again: 0 when it may now
func (l *limiter) wait(address string, name string) time.Duration {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	now := l.now()
	longest := time.Duration(0)
	for _, key := range []string{address, pairKey(address, name)} {
		if f := l.byKey[key]; f != nil && f.until.After(now) && f.until.Sub(now) > longest {
			longest = f.until.Sub(now)
		}
	}
	return longest
}

// failed counts a failure of the name from the address
func (l *limiter) failed(address string, name string) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	now := l.now()
	pair := l.count(pairKey(address, name), now)
	if pair.count >= failuresFree {
		wait := maxWait
		if doublings := pair.count - failuresFree; doublings < int(math.Log2(float64(maxWait/time.Second))) {
			wait = time.Second << doublings
		}
		pair.until = now.Add(wait)
	}
	if all := l.count(address, now); all.count >= failuresPerAddress {
		all.until = now.Add(maxWait)
	}
	l.prune(now)
}

// count adds a failure to a key, starting again after failureWindow without any
func (l *limiter) count(key string, now time.Time) *failures {
	f := l.byKey[key]
	if f == nil || (now.Sub(f.last) > failureWindow && !f.until.After(now)) {
		f = &failures{}
		l.byKey[key] = f
	}
	f.count++
	f.last = now
	return f
}

// succeeded forgets the failures of the name from the address
func (l *limiter) succeeded(address string, name string) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	delete(l.byKey, pairKey(address, name))
}

// prune drops the counts that ended, once there are too many; all of them when they have not
func (l *limiter) prune(now time.Time) {
	if len(l.byKey) <= maxCounted {
		return
	}
	for key, f := range l.byKey {
		if now.Sub(f.last) > failureWindow && !f.until.After(now) {
			delete(l.byKey, key)
		}
	}
	if len(l.byKey) > maxCounted {
		l.byKey = map[string]*failures{}
	}
}

// WithClientAddress tells the authenticator who sends a request: the address the router reads
// (X-Forwarded-For from the trusted proxies)
func (a *Authenticator) WithClientAddress(address func(r *http.Request) string) *Authenticator {
	a.clientAddress = address
	return a
}

// address is who sends the request, as the router reads it; else the connection's address
func (a *Authenticator) address(r *http.Request) string {
	if a.clientAddress != nil {
		return a.clientAddress(r)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// limited answers an attempt sent too soon: 429 with Retry-After (JSON for the pages), the
// sign-in page with error=too_many for a plain form
func (a *Authenticator) limited(w http.ResponseWriter, r *http.Request, wait time.Duration, next string, page bool) {
	seconds := int(math.Ceil(wait.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	if page {
		writeJSON(w, http.StatusTooManyRequests, map[string]interface{}{"message": "Too many attempts", "reason": "too_many", "retryAfter": seconds})
		return
	}
	http.Redirect(w, r, signInURL(next, "too_many"), http.StatusSeeOther)
}
