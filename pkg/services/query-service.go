package services

import (
	"sort"
	"strings"
	"time"

	integrations_output_models "github.com/wufe/polo/pkg/integrations/models/output"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/models/output"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

type QueryService struct {
	isDev              bool
	sessionStorage     *storage.Session
	applicationStorage *storage.Application
	log                logging.Logger
}

func NewQueryService(environment utils.Environment, storage *storage.Session, applicationStorage *storage.Application, log logging.Logger) *QueryService {
	s := &QueryService{
		isDev:              environment.IsDev(),
		sessionStorage:     storage,
		applicationStorage: applicationStorage,
		log:                log,
	}
	return s
}

func (s *QueryService) GetAllApplications() []*models.Application {
	return s.applicationStorage.GetAll()
}

func (s *QueryService) GetAllAliveSessions() []*models.Session {
	return s.sessionStorage.GetAllAliveSessions()
}

// GetSession returns a session by its UUID, undependently from its status
func (s *QueryService) GetSession(uuid string) *models.Session {
	var foundSession *models.Session
	for _, session := range s.sessionStorage.GetAll() {
		if session.UUID == uuid {
			foundSession = session
		}
	}
	return foundSession
}

func (s *QueryService) GetAliveSession(uuid string) *models.Session {
	var foundSession *models.Session
	for _, session := range s.sessionStorage.GetAllAliveSessions() {
		if session.UUID == uuid {
			foundSession = session
		}
	}

	return foundSession
}

func (s *QueryService) GetSessionStatus(uuid string) (output.SessionStatus, error) {
	session := s.sessionStorage.GetByUUID(uuid)
	if session == nil {
		return output.SessionStatus{}, ErrSessionNotFound
	}
	status := models.MapSessionStatus(session)
	// What the session that replaces it does (the helper shows it: helper.activity)
	last := s.sessionStorage.GetLastByCheckout(session.ApplicationName, session.Checkout)
	status.Activity = models.MapSessionActivity(session, last, time.Now())
	return status, nil
}

func (s *QueryService) GetSessionIntegrationsStatus(uuid string) (*integrations_output_models.Session, error) {
	session := s.sessionStorage.GetByUUID(uuid)
	if session == nil {
		return nil, ErrSessionNotFound
	}
	return models.MapIntegrations(session.Integrations), nil
}

func (s *QueryService) GetSessionMetrics(uuid string) ([]models.Metric, error) {
	session := s.GetAliveSession(uuid)
	if session == nil {
		return nil, ErrSessionNotFound
	}
	return session.Metrics, nil
}

func (s *QueryService) GetSessionLogsAndStatus(uuid string, lastLogUUID string) ([]models.Log, models.SessionStatus, error) {
	session := s.GetAliveSession(uuid)
	if session == nil {
		return nil, models.SessionStatusStarting, ErrSessionNotFound
	}

	sessionLogs := session.GetLogs()
	retLogs := sessionLogs
	if lastLogUUID != "" && lastLogUUID != "<none>" {
		for i, log := range sessionLogs {
			if log.UUID == lastLogUUID {
				retLogs = sessionLogs[i+1:]
				break
			}
		}
		// A last log no longer kept (the oldest logs get dropped) gets all of them:
		// clients store logs by UUID, so the ones they have are not duplicated
	}

	return retLogs, session.GetStatus(), nil
}

func (s *QueryService) GetSessionTTY(uuid string) (utils.TTY, models.SessionStatus, error) {
	session := s.GetSession(uuid)
	if session == nil {
		return nil, models.SessionStatusStarting, ErrSessionNotFound
	}

	return session.GetTTYOutput().GetReadSeeker(), session.GetStatus(), nil
}

// GetMatchingCheckoutBySmartUrl
// The rawInput parameter is without prefix "/s/"
func (s *QueryService) GetMatchingCheckoutBySmartUrl(rawInput string) (checkout string, application string, path string, found bool, foundSession *models.Session) {
	var defaultApp *models.Application
	apps := s.applicationStorage.GetAll()
	for _, app := range apps {
		conf := app.GetConfiguration()
		if conf.IsDefault {
			defaultApp = app
			break
		}
	}
	if defaultApp == nil {
		return "", "", "", false, nil
	}

	// First of all, we check for a RUNNING (started) session with the same checkout.
	// The URL is formed like /s/<branch> or /s/<branch>/<path>: with both "feature" and
	// "feature/x", /s/feature/x/page is "feature/x", the longest match.
	sessions := s.sessionStorage.GetAliveApplicationSession(defaultApp)
	startedByCheckout := map[string]*models.Session{}
	for _, session := range sessions {
		if session.GetStatus() == models.SessionStatusStarted {
			if _, exists := startedByCheckout[session.Checkout]; !exists {
				startedByCheckout[session.Checkout] = session
			}
		}
	}
	if checkout, path, found := longestCheckoutMatch(rawInput, mapKeys(startedByCheckout), true); found {
		return checkout, defaultApp.GetConfiguration().Name, path, true, startedByCheckout[checkout]
	}

	// Then we check by all existing objects (tag, branch, commit)
	// through the objectsToHashMap
	var objectsToHashMap map[string]string
	defaultApp.WithRLock(func(a *models.Application) {
		objectsToHashMap = a.ObjectsToHashMap
	})
	if checkout, path, found := longestCheckoutMatch(rawInput, mapKeys(objectsToHashMap), true); found {
		return checkout, defaultApp.GetConfiguration().Name, path, true, nil
	}
	// A commit no branch or tag points to
	if id, path, _ := strings.Cut(rawInput, "/"); id != "" {
		if _, _, found := defaultApp.LookupCommit(id); found {
			return id, defaultApp.GetConfiguration().Name, path, true, nil
		}
	}
	return "", "", "", false, nil
}

// longestCheckoutMatch finds the longest checkout (branch, tag or commit) input starts with,
// followed by "/" or by nothing, and returns it with the rest of input.
// Map iteration order used to decide between "feature" and "feature/x".
// With trimSlash, the "/" separating the checkout from the rest is not returned.
func longestCheckoutMatch(input string, checkouts []string, trimSlash bool) (checkout string, rest string, found bool) {
	for _, candidate := range checkouts {
		if candidate == "" || len(candidate) <= len(checkout) {
			continue
		}
		if input == candidate || strings.HasPrefix(input, candidate+"/") {
			checkout = candidate
			found = true
		}
	}
	if !found {
		return "", "", false
	}
	rest = strings.TrimPrefix(input, checkout)
	if trimSlash {
		rest = strings.TrimPrefix(rest, "/")
	}
	return checkout, rest, true
}

func mapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func (s *QueryService) GetMatchingCheckoutByPermalink(rawInput string) (checkout string, application string, path string, found bool) {
	// Format: <app-hash>/<commit-id>/<path>?
	if !strings.Contains(rawInput, "/") {
		return "", "", "", false
	}
	var foundApp *models.Application
	apps := s.applicationStorage.GetAll()
	appHashPrefix := ""
	for _, app := range apps {
		conf := app.GetConfiguration()
		appHashPrefix = conf.Hash + "/"
		if strings.HasPrefix(rawInput, appHashPrefix) {
			rawInput = strings.TrimPrefix(rawInput, appHashPrefix)
			foundApp = app
			application = conf.Name
			break
		}
	}
	if foundApp == nil {
		return "", "", "", false
	}
	// "rawInput" is now stripped of the app-hash prefix
	// New format: <commit-id>/<path>?
	// where <path> may contain other "/"s
	// That's why we are using SplitN with N = 2
	// e.g. <commit-id>/1/2/3 -> [<commit-id>, "1/2/3"]
	chunks := strings.SplitN(rawInput, "/", 2)
	commitID := chunks[0]
	_, _, found = foundApp.LookupCommit(commitID)
	if !found {
		// Does not exist a commit with that ID
		return "", "", "", false
	}
	checkout = commitID
	if len(chunks) > 1 {
		path = chunks[1]
	}
	return checkout, application, path, found
}

func (s *QueryService) GetMatchingCheckoutByForwardLink(rawInput string) (checkout string, application string, path string, found bool) {
	// Format: <app-hash>?/(<commit-id>|<branch-name>)?/<path>?
	apps := s.applicationStorage.GetAll()
	var specificApp *models.Application
	var specificAppConfiguration models.ApplicationConfiguration
	var defaultApp *models.Application
	var defaultAppConfiguration models.ApplicationConfiguration
	for _, app := range apps {
		conf := app.GetConfiguration()
		// Store app if is default,
		// in case no specific app is found
		if conf.IsDefault {
			defaultApp = app
			defaultAppConfiguration = conf
		}
		// Try to match app against its app hash
		appHashPrefix := conf.Hash + "/"
		if strings.HasPrefix(rawInput, appHashPrefix) {
			// Remove app hash prefix from the raw input
			rawInput = strings.TrimPrefix(rawInput, appHashPrefix)
			specificApp = app
			specificAppConfiguration = conf
		}
	}
	// Populate foundApp with the corresponding app or the default app (as fallback)
	var foundApp *models.Application = specificApp
	var foundAppName string = specificAppConfiguration.Name
	var foundAppConfiguration models.ApplicationConfiguration = specificAppConfiguration
	if foundApp == nil {
		foundApp = defaultApp
		foundAppName = defaultAppConfiguration.Name
		foundAppConfiguration = defaultAppConfiguration
	}
	// If no app has been set as default, return negatives result
	if foundApp == nil {
		return "", "", "", false
	}
	// Format: (<commit-id>|<branch-name>)?/<path>?
	// <branch-name> may contain other "/"s
	// <path> may contain other "/"s
	var objectsToHashMap map[string]string
	foundApp.WithRLock(func(a *models.Application) {
		objectsToHashMap = a.ObjectsToHashMap
	})

	// The longest checkout wins ("feature/x" over "feature"), and it must end at a "/":
	// "feature-2/page" used to match "feature", leaving "-2/page" as the path
	if commitOrName, rest, found := longestCheckoutMatch(rawInput, mapKeys(objectsToHashMap), false); found {
		return commitOrName, foundAppName, rest, true
	}
	// A commit no branch or tag points to
	if id, rest, hasRest := strings.Cut(rawInput, "/"); id != "" {
		if _, _, found := foundApp.LookupCommit(id); found {
			if hasRest {
				rest = "/" + rest
			}
			return id, foundAppName, rest, true
		}
	}

	// Format: /<path>?
	// No commits, branchs, tags or objects in general found.
	// Try to fallback on the branch flagged as "main" (the first one, by name)
	var branchesMap map[string]*models.Branch
	foundApp.WithRLock(func(a *models.Application) {
		branchesMap = a.BranchesMap
	})
	branchNames := mapKeys(branchesMap)
	sort.Strings(branchNames)
	for _, branchName := range branchNames {
		if foundAppConfiguration.Branches.BranchIsMain(branchName, s.log) {
			return branchName, foundAppName, rawInput, true
		}
	}
	return "", "", "", false
}

func (s *QueryService) GetFailedSessions() []*models.Session {
	return s.sessionStorage.GetSessionsByCategory(storage.SessionCategoryFailedToStart)
}

func (s *QueryService) GetSeenFailedSessions() []*models.Session {
	return s.sessionStorage.GetSessionsByCategory(storage.SessionCategoryFailedToStartAcknowledged)
}

// Retrieve a failed session, search through seen and unseen
func (s *QueryService) GetFailedSession(uuid string) (*models.Session, error) {
	unacknowledged := s.GetFailedSessions()
	var foundSession *models.Session
	for _, session := range unacknowledged {
		if session.UUID == uuid {
			foundSession = session
		}
	}
	if foundSession == nil {
		acknowledged := s.GetSeenFailedSessions()
		for _, session := range acknowledged {
			if session.UUID == uuid {
				foundSession = session
			}
		}
		if foundSession == nil {
			return nil, ErrSessionNotFound
		}
	}
	return foundSession, nil
}

func (s *QueryService) GetFailedSessionLogs(uuid string) ([]models.Log, error) {
	session, err := s.GetFailedSession(uuid)
	if err != nil {
		return nil, ErrSessionNotFound
	}
	return session.GetLogs(), nil
}

func (s *QueryService) MarkFailedSessionAsSeen(uuid string) {
	session, err := s.GetFailedSession(uuid)
	if err == nil {
		s.sessionStorage.RemoveSessionFromCategory(storage.SessionCategoryFailedToStart, uuid)
		s.sessionStorage.AddSessionToCategory(storage.SessionCategoryFailedToStartAcknowledged, session)
	}
}

// GetSessionHealthcheck returns how the health of a session (alive or not) is checked
func (s *QueryService) GetSessionHealthcheck(uuid string) (*output.SessionHealthcheck, error) {
	session := s.GetSession(uuid)
	if session == nil {
		return nil, ErrSessionNotFound
	}
	h := session.GetConfiguration().Healthcheck
	return &output.SessionHealthcheck{
		Enabled: h.IsEnabled(), Method: h.Method, URL: h.URL, Status: h.Status,
		MaxRetries: h.MaxRetries, RetryInterval: h.RetryInterval,
	}, nil
}
