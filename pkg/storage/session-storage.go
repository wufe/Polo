package storage

import (
	"encoding/json"
	"slices"
	"sort"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

const (
	// maxDeadSessions is how many dead sessions are kept in memory, the most recent ones,
	// so that their status (and the session that replaced them) can still be asked for.
	maxDeadSessions = 100
	// maxLastSessions is how many checkouts remember their last session once it leaves
	// the storage: the fetch worker uses it to decide whether to rebuild a watched branch.
	maxLastSessions = 1000
	// maxFailedSessions caps each list of failed sessions shown in the dashboard
	maxFailedSessions = 50
)

// Session is the session storage.
// Contains methods to access and store sessions into the database
//
// Alive sessions stay in memory; dead ones are kept for a while (maxDeadSessions)
// and then dropped: before, every session ever built stayed in memory with its logs.
type Session struct {
	utils.RWLocker
	database           Database
	sessions           []*models.Session
	lastByCheckout     map[string]*models.Session
	lastByCheckoutKeys []string // insertion order, to drop the oldest
	sessionsByCategory *SessionsByCategory
	log                logging.Logger
}

// NewSession creates new database storage
func NewSession(db Database, mutexBuilder utils.MutexBuilder, logger logging.Logger) *Session {
	session := &Session{
		RWLocker:           mutexBuilder(),
		database:           db,
		sessions:           make([]*models.Session, 0),
		lastByCheckout:     make(map[string]*models.Session),
		sessionsByCategory: newSessionsByCategory(mutexBuilder),
		log:                logger,
	}
	return session
}

func checkoutKey(applicationName string, checkout string) string {
	return applicationName + "\x00" + checkout
}

// rememberLast records session as the last one built for its checkout.
// The caller holds the lock.
func (s *Session) rememberLast(session *models.Session) {
	key := checkoutKey(session.ApplicationName, session.Checkout)
	if _, exists := s.lastByCheckout[key]; !exists {
		s.lastByCheckoutKeys = append(s.lastByCheckoutKeys, key)
	}
	s.lastByCheckout[key] = session
	for len(s.lastByCheckoutKeys) > maxLastSessions {
		oldest := s.lastByCheckoutKeys[0]
		s.lastByCheckoutKeys = s.lastByCheckoutKeys[1:]
		delete(s.lastByCheckout, oldest)
	}
}

// prune drops the oldest dead sessions past maxDeadSessions.
// The caller holds the lock; dropped sessions are returned.
func (s *Session) prune() []*models.Session {
	dead := 0
	for _, session := range s.sessions {
		if !session.IsAlive() {
			dead++
		}
	}
	if dead <= maxDeadSessions {
		return nil
	}
	toDrop := dead - maxDeadSessions
	kept := make([]*models.Session, 0, len(s.sessions)-toDrop)
	dropped := []*models.Session{}
	for _, session := range s.sessions {
		if toDrop > 0 && !session.IsAlive() {
			toDrop--
			dropped = append(dropped, session)
			continue
		}
		kept = append(kept, session)
	}
	s.sessions = kept
	return dropped
}

// release frees the resources of sessions that left the storage,
// unless they are still listed among the failed sessions
func (s *Session) release(sessions []*models.Session) {
	for _, session := range sessions {
		if !s.isInAnyCategory(session) && s.GetByUUID(session.UUID) == nil {
			session.ReleaseResources()
		}
	}
}

// LoadSessions given an application, restores its sessions
// retrieving them from the database
func (s *Session) LoadSessions(application *Application, sessionBuilder *models.SessionBuilder) {
	sessions := []*models.Session{}
	deadUUIDs := []string{}
	stored, err := s.database.LoadSessions()
	for id, data := range stored {
		var session models.Session
		if unmarshalErr := json.Unmarshal(data, &session); unmarshalErr != nil {
			s.log.Errorf("Could not read the stored session %s: %s", id, unmarshalErr.Error())
			continue
		}
		if session.Status.IsAlive() {
			sessions = append(sessions, sessionBuilder.Build(&session))
		} else {
			deadUUIDs = append(deadUUIDs, id)
		}
	}
	// Dead sessions are never loaded: older versions left the failed ones in the database
	if deleteErr := s.database.DeleteSessions(deadUUIDs...); deleteErr != nil {
		s.log.Errorf("Error while deleting dead sessions: %s", deleteErr.Error())
	}
	// A held session is the last of its checkout (the newest commit): after the one it replaces
	sort.SliceStable(sessions, func(i, j int) bool { return !sessions[i].IsHeld() && sessions[j].IsHeld() })
	for _, session := range sessions {
		app := application.Get(session.ApplicationName)
		session.Application = app
		if session.Application == nil {
			s.log.Errorf("Session with id %s and application name %s could not be attached to any configured application. Shutdown it manually.", session.UUID, session.ApplicationName)
			s.Delete(session)
		} else {
			// Only with its application: its configuration is the application's
			session.InitializeConfiguration()
			session.InitializeL4Forwards()
			s.Lock()
			s.sessions = append(s.sessions, session)
			s.rememberLast(session)
			s.Unlock()
		}
	}
	// The held sessions wait again to replace theirs (recycle.replace: confirm)
	for _, session := range s.sessions {
		if !session.IsHeld() {
			continue
		}
		replaced := []*models.Session{}
		for _, uuid := range session.HeldReplaces {
			if r := s.GetByUUID(uuid); r != nil && r.IsAlive() {
				replaced = append(replaced, r)
			}
		}
		session.Hold(replaced)
		s.log.Infof("[%s %s] Waiting again for a confirmation to replace %d sessions", session.ApplicationName, session.UUID[:8], len(replaced))
	}
	s.log.Infof("Loaded %d sessions", len(s.sessions))
	if err != nil {
		s.log.Errorf("Error while loading sessions: %s", err.Error())
	}
}

// Add stores a session
// Database-wise works as an upsert
func (s *Session) Add(session *models.Session) {
	s.log.Tracef("Storing session %s", session.UUID)
	existing := s.GetByUUID(session.UUID)
	if existing != nil {
		return
	}
	s.Lock()
	s.sessions = append(s.sessions, session)
	s.rememberLast(session)
	dropped := s.prune()
	s.Unlock()
	s.internalUpdate(session)
	s.release(dropped)
}

// Update updates a session.
// Database-wise works as an upsert
func (s *Session) Update(session *models.Session) {
	s.log.Tracef("Updating session %s", session.UUID)
	s.internalUpdate(session)
}

func (s *Session) internalUpdate(session *models.Session) {
	session.RLock()
	result, err := json.Marshal(session)
	session.RUnlock()
	if err == nil {
		err = s.database.SaveSession(session.UUID, result)
	}
	if err != nil {
		s.log.Errorf("Error while persisting session %s: %s", session.UUID, err.Error())
	}
}

// Delete removes a session from the database.
// In memory it stays among the most recent dead sessions for a while.
func (s *Session) Delete(session *models.Session) {
	s.log.Tracef("Deleting session %s", session.UUID)
	if err := s.database.DeleteSessions(session.UUID); err != nil {
		s.log.Errorf("Error while deleting session %s: %s", session.UUID, err.Error())
	}
	s.Lock()
	dropped := s.prune()
	s.Unlock()
	s.release(dropped)
}

// GetLastByCheckout retrieves the last session built for a checkout of an application,
// alive or not. A session that already left the storage is still returned,
// stripped of its logs (see models.Session.ReleaseResources).
func (s *Session) GetLastByCheckout(applicationName string, checkout string) *models.Session {
	s.RLock()
	defer s.RUnlock()
	return s.lastByCheckout[checkoutKey(applicationName, checkout)]
}

// AliveByApplicationCount retrieves the number of sessions of an application
func (s *Session) AliveByApplicationCount(application *models.Application) int {
	s.log.Trace("Getting alive sessions count by application")
	count := 0
	for _, session := range s.GetAll() {
		if session.Application == application && session.IsAlive() {
			count++
		}
	}
	return count
}

// GetByApplicationName retrieves a slice of sessions given their app name
func (s *Session) GetByApplicationName(app string) []*models.Session {
	ret := []*models.Session{}
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		if session.ApplicationName == app {
			ret = append(ret, session)
		}
	}
	return ret
}

// GetByUUID retrieves a session given its UUID
func (s *Session) GetByUUID(uuid string) *models.Session {
	var foundSession *models.Session
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		if session.UUID == uuid {
			foundSession = session
		}
	}
	return foundSession
}

// GetAll retrieves all sessions
func (s *Session) GetAll() []*models.Session {
	s.log.Trace("Getting all alive sessions")
	s.RLock()
	filteredSessions := make([]*models.Session, 0, len(s.sessions))
	sessions := s.sessions
	s.RUnlock()
	filteredSessions = append(filteredSessions, sessions...)
	return filteredSessions
}

// GetAllAliveSessions retrieves a slice of sessions whose status is "alive".
// A session is "alive" if it can or is about to ready for being used
func (s *Session) GetAllAliveSessions() []*models.Session {
	s.log.Trace("Getting all alive sessions")
	filteredSessions := []*models.Session{}
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		status := session.GetStatus()
		if status.IsAlive() {
			filteredSessions = append(filteredSessions, session)
		}
	}
	return filteredSessions
}

// GetAllAliveApplicationSessions retrieves a slice of sessions whose status is "alive".
// A session is "alive" if it can or is about to ready for being used
// The sessions are further filtered by their application ID
func (s *Session) GetAllAliveApplicationSessions(appID string) []*models.Session {
	allSessions := s.GetAllAliveSessions()
	filteredSessions := []*models.Session{}
	for _, session := range allSessions {
		conf := session.GetConfiguration()
		id := conf.ID
		if id == appID {
			filteredSessions = append(filteredSessions, session)
		}
	}
	return filteredSessions
}

// GetReplaceableApplicationSessions retrieves the alive sessions of a checkout of an application
// that no other session replaces yet: the ones a new session of the checkout replaces
func (s *Session) GetReplaceableApplicationSessions(appID string, checkout string) []*models.Session {
	found := []*models.Session{}
	for _, session := range s.GetAllAliveApplicationSessions(appID) {
		if session.Checkout == checkout && session.GetReplacedBy() == nil {
			found = append(found, session)
		}
	}
	return found
}

// GetAliveApplicationSessionByCheckout retrieves a single session identified by its
// status (which must be "alive") and by its checkout
func (s *Session) GetAliveApplicationSessionByCheckout(checkout string, application *models.Application) *models.Session {
	s.log.Trace("Getting alive session by checkout")
	var foundSession *models.Session
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		if session.Application == application && session.Checkout == checkout && session.Status.IsAlive() {
			// The session a held one waits to replace keeps serving the checkout
			if foundSession == nil || !session.IsHeld() {
				foundSession = session
			}
		}
	}
	return foundSession
}

// GetAliveApplicationSessionByCommitIDAndPaths is GetAliveApplicationSessionByCommitID for a
// session checked out with paths: one of the same commit with other paths (the configuration's
// before they changed) is not it
func (s *Session) GetAliveApplicationSessionByCommitIDAndPaths(commitID string, application *models.Application, paths []string) *models.Session {
	var foundSession *models.Session
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		if session.Application == application && session.CommitID == commitID && session.Status.IsAlive() && slices.Equal(session.GetPaths(), paths) {
			foundSession = session
		}
	}
	return foundSession
}

// GetAliveApplicationSessionByCommitID retrieves a single session identified by its
// status (which must be "alive") and by its commitID
func (s *Session) GetAliveApplicationSessionByCommitID(commitID string, application *models.Application) *models.Session {
	s.log.Trace("Getting alive session by commitID")
	var foundSession *models.Session
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		if session.Application == application && session.CommitID == commitID && session.Status.IsAlive() {
			foundSession = session
		}
	}
	return foundSession
}

// GetAliveApplicationSession retrieves all "alive" sessions of an application
func (s *Session) GetAliveApplicationSession(application *models.Application) []*models.Session {
	s.log.Trace("Getting alive session in application")
	foundSessions := []*models.Session{}
	s.RLock()
	sessions := s.sessions
	s.RUnlock()
	for _, session := range sessions {
		if session.Application == application && session.Status.IsAlive() {
			foundSessions = append(foundSessions, session)
		}
	}
	return foundSessions
}

const (
	SessionCategoryFailedToStart SessionCategory = "failed_to_start"
	// Failed sessions that are acknowledged by the user
	// A session goes from SessionCategoryFailedToStart to SessionCategoryFailedToStartAcknowledged
	// when a user sees its logs from the frontend
	SessionCategoryFailedToStartAcknowledged SessionCategory = "failed_to_start_ack"
)

type SessionCategory string

type SessionsByCategory struct {
	utils.RWLocker

	Data map[SessionCategory][]*models.Session
}

func newSessionsByCategory(mutexBuilder utils.MutexBuilder) *SessionsByCategory {
	return &SessionsByCategory{
		RWLocker: mutexBuilder(),
		Data:     make(map[SessionCategory][]*models.Session),
	}
}

func (s *Session) AddSessionToCategory(category SessionCategory, session *models.Session) {
	s.sessionsByCategory.Lock()
	sessions := append(s.sessionsByCategory.Data[category], session)
	dropped := []*models.Session{}
	if len(sessions) > maxFailedSessions {
		dropped = append(dropped, sessions[:len(sessions)-maxFailedSessions]...)
		sessions = append([]*models.Session(nil), sessions[len(sessions)-maxFailedSessions:]...)
	}
	s.sessionsByCategory.Data[category] = sessions
	s.sessionsByCategory.Unlock()
	s.release(dropped)
}

func (s *Session) isInAnyCategory(session *models.Session) bool {
	s.sessionsByCategory.RLock()
	defer s.sessionsByCategory.RUnlock()
	for _, sessions := range s.sessionsByCategory.Data {
		for _, sess := range sessions {
			if sess == session {
				return true
			}
		}
	}
	return false
}
func (s *Session) RemoveSessionFromCategory(category SessionCategory, sessionUUID string) {
	s.sessionsByCategory.Lock()
	defer s.sessionsByCategory.Unlock()
	newSessions := []*models.Session{}
	for _, session := range s.sessionsByCategory.Data[category] {
		if session.UUID != sessionUUID {
			newSessions = append(newSessions, session)
		}
	}
	s.sessionsByCategory.Data[category] = newSessions
}

func (s *Session) GetSessionsByCategory(category SessionCategory) []*models.Session {
	s.sessionsByCategory.RLock()
	defer s.sessionsByCategory.RUnlock()

	// Find all sessions by category
	var foundSessions []*models.Session
	if sessions, exists := s.sessionsByCategory.Data[category]; exists {
		foundSessions = sessions
	} else {
		foundSessions = []*models.Session{}
	}
	return foundSessions
}

func (s *Session) GetAllSessionsNames() []string {
	s.RLock()
	defer s.RUnlock()
	names := make([]string, 0, len(s.sessions))
	for _, session := range s.sessions {
		names = append(names, session.Alias)
	}
	return names
}
