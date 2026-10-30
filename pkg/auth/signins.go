package auth

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wufe/polo/pkg/storage"
)

// The browsers signed in: each cookie names its sign-in (ticket.S), which polo.db keeps
// (sign_ins) with the stamp of its credential when it was made. A cookie is good while its
// sign-in is there with the stamp of now: deleting a sign-in signs that browser out, a new stamp
// (a new password, a user signed out) all of theirs. Only this Polo writes them, so they are
// kept in memory too. A cookie made before Polo kept them names none, and is good until it expires.

// seenEvery is how often the last request of a browser is written down
const seenEvery = time.Minute

type signIns struct {
	mutex    sync.Mutex
	byID     map[string]storage.SignInRecord
	database storage.Database
}

func newSignIns(database storage.Database) *signIns {
	s := &signIns{byID: map[string]storage.SignInRecord{}, database: database}
	if database == nil {
		return s
	}
	database.DeleteExpiredSignIns(time.Now())
	if records, err := database.LoadSignIns(); err == nil {
		for _, record := range records {
			s.byID[record.ID] = record
		}
	}
	return s
}

func (s *signIns) add(record storage.SignInRecord) error {
	if s.database != nil {
		if err := s.database.SaveSignIn(record); err != nil {
			return err
		}
		if id, user := strings.CutPrefix(record.Who, "u:"); user {
			s.database.TouchUser(id, record.CreatedAt)
		}
	}
	s.mutex.Lock()
	s.byID[record.ID] = record
	s.mutex.Unlock()
	return nil
}

// seen tells whether a sign-in of who, with that stamp, is still there, and records the request
func (s *signIns) seen(id string, who string, stamp string, at time.Time) bool {
	s.mutex.Lock()
	record, ok := s.byID[id]
	if !ok || record.Who != who || record.Stamp != stamp || at.After(record.ExpiresAt) {
		s.mutex.Unlock()
		return false
	}
	touch := at.Sub(record.LastSeenAt) >= seenEvery
	if touch {
		record.LastSeenAt = at
		s.byID[id] = record
	}
	s.mutex.Unlock()
	if touch && s.database != nil {
		go func() {
			s.database.TouchSignIn(id, at)
			if user, ok := strings.CutPrefix(who, "u:"); ok {
				s.database.TouchUser(user, at)
			}
		}()
	}
	return true
}

// of are the sign-ins of who that are still good with stamp, the last seen first
func (s *signIns) of(who string, stamp string, now time.Time) []storage.SignInRecord {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	found := []storage.SignInRecord{}
	for _, record := range s.byID {
		if record.Who == who && record.Stamp == stamp && now.Before(record.ExpiresAt) {
			found = append(found, record)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].LastSeenAt.After(found[j].LastSeenAt) })
	return found
}

// remove deletes sign-ins: those browsers are signed out
func (s *signIns) remove(ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	if s.database != nil {
		if err := s.database.DeleteSignIns(ids...); err != nil {
			return err
		}
	}
	s.mutex.Lock()
	for _, id := range ids {
		delete(s.byID, id)
	}
	s.mutex.Unlock()
	return nil
}

// clear deletes every sign-in (everybody signed out)
func (s *signIns) clear() error {
	if s.database != nil {
		if err := s.database.DeleteSignIns(); err != nil {
			return err
		}
	}
	s.mutex.Lock()
	s.byID = map[string]storage.SignInRecord{}
	s.mutex.Unlock()
	return nil
}

// prune deletes the sign-ins no cookie can use any more: expired, or of a credential whose stamp
// changed or that is gone
func (s *signIns) prune(now time.Time, stampOf func(who string) (string, bool)) {
	s.mutex.Lock()
	stale := []string{}
	for id, record := range s.byID {
		if stamp, ok := stampOf(record.Who); !ok || stamp != record.Stamp || now.After(record.ExpiresAt) {
			stale = append(stale, id)
		}
	}
	s.mutex.Unlock()
	s.remove(stale...)
}

// SignInsOf are the browsers a user of polo.db is signed in with
func (a *Authenticator) SignInsOf(user storage.UserRecord) []storage.SignInRecord {
	return a.signIns.of(userRef(user), user.Stamp, time.Now())
}

// SignOutBrowser signs a user out of one browser
func (a *Authenticator) SignOutBrowser(user storage.UserRecord, id string) error {
	for _, record := range a.SignInsOf(user) {
		if record.ID == id {
			if err := a.signIns.remove(id); err != nil {
				return err
			}
			a.log.Infof("User %s signed out of a browser", describe(user))
			return nil
		}
	}
	return ErrNoSignIn
}

// PruneSignIns forgets the sign-ins no cookie can use any more
func (a *Authenticator) PruneSignIns() {
	a.signIns.prune(time.Now(), func(who string) (string, bool) {
		identity, stamp := a.credential(who)
		return stamp, identity != nil
	})
}

// newSignIn is the cookie of a credential for the browser of a request, and its sign-in; the
// sign-in the request's cookie names (the browser signing in again) goes
func (a *Authenticator) newSignIn(r *http.Request, identity *Identity, stamp string) (string, error) {
	now := time.Now()
	if current := a.fromRequestCookie(r); current != nil && current.SignIn != "" {
		a.signIns.remove(current.SignIn)
	}
	record := storage.SignInRecord{
		ID: randomString(), Who: identity.Who, Stamp: stamp, UserAgent: clip(r.UserAgent(), 300), Address: a.address(r),
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(a.ttl),
	}
	if err := a.signIns.add(record); err != nil {
		// Signed in all the same, with a cookie the administration cannot sign out alone
		a.log.Errorf("The sign-in of %s is not kept: %s", identity.Name, err)
		record.ID = ""
	}
	return a.ticket(identity, stamp, record.ID)
}

// fromRequestCookie is who the cookie of a request names, when it is still good
func (a *Authenticator) fromRequestCookie(r *http.Request) *Identity {
	if cookie, err := r.Cookie(CookieName); err == nil {
		return a.fromCookie(cookie.Value)
	}
	return nil
}

func clip(value string, length int) string {
	if len(value) > length {
		return value[:length]
	}
	return value
}
