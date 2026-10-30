package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/storage"
)

// API keys are what a user of polo.db makes for a machine: a coding agent (MCP), a script. They
// go as "Authorization: Bearer polo_…" on Polo's own paths, and act as their user restricted to
// their capabilities (and maybe to some applications): a key may what its user's role may there
// and what it was given, both. A key ends with its user (deleted, disabled) and when it expires.
// Polo keeps its hash only: the key is shown once, when it is made.

const keyPrefix = "polo_"

var (
	ErrKeyName            = errors.New("a key has a name of 1 to 64 characters")
	ErrKeyCapabilities    = errors.New("a key has at least one capability, among the ones its user's role has")
	ErrKeyApplication     = errors.New("no application of that name")
	errNoKey              = errors.New("no such key")
	keyCapabilitiesAndApp = append(append([]Capability{}, applicationCapabilities...), Manager)
)

// KeyCapabilities are the capabilities a key may be given: the applications' and manager
func KeyCapabilities() []Capability {
	return keyCapabilitiesAndApp
}

// mayGive tells whether a role has a capability somewhere, so that its user may give it to a key
func (a *Authenticator) mayGive(role Role, capability Capability) bool {
	if role == Admin || capability == Manager {
		return true
	}
	if a.Grants(role, "", "")[capability] {
		return true
	}
	if a.applicationNames != nil {
		for _, name := range a.applicationNames() {
			if a.Grants(role, name, "")[capability] {
				return true
			}
		}
	}
	return false
}

// GivableCapabilities are the capabilities a user may give their keys: the ones their role has
// somewhere, and manager
func (a *Authenticator) GivableCapabilities(role Role) []Capability {
	givable := []Capability{}
	for _, capability := range keyCapabilitiesAndApp {
		if a.mayGive(role, capability) {
			givable = append(givable, capability)
		}
	}
	return givable
}

// ApplicationNames are the applications of Polo, by name
func (a *Authenticator) ApplicationNames() []string {
	if a.applicationNames == nil {
		return []string{}
	}
	return a.applicationNames()
}

// CreateAPIKey makes a key for a user of polo.db; the key itself is returned this once
func (a *Authenticator) CreateAPIKey(userID string, name string, capabilities []Capability, applications []string, expires time.Time) (storage.APIKeyRecord, string, error) {
	user, ok := a.users.ByID(userID)
	if !ok || user.Disabled {
		return storage.APIKeyRecord{}, "", ErrNotAUser
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return storage.APIKeyRecord{}, "", ErrKeyName
	}
	role, _ := ParseRole(user.Role)
	if len(capabilities) == 0 {
		return storage.APIKeyRecord{}, "", ErrKeyCapabilities
	}
	names := []string{}
	for _, capability := range capabilities {
		known := false
		for _, c := range keyCapabilitiesAndApp {
			known = known || c == capability
		}
		if !known || !a.mayGive(role, capability) {
			return storage.APIKeyRecord{}, "", ErrKeyCapabilities
		}
		names = append(names, string(capability))
	}
	for _, application := range applications {
		if _, found := a.applications(application, ""); a.applications == nil || !found {
			return storage.APIKeyRecord{}, "", ErrKeyApplication
		}
	}
	random := make([]byte, 32)
	rand.Read(random)
	key := keyPrefix + base64.RawURLEncoding.EncodeToString(random)
	hash := sha256.Sum256([]byte(key))
	record := storage.APIKeyRecord{
		ID: uuid.NewString(), UserID: user.ID, Name: name, Hash: hash[:], Prefix: key[:len(keyPrefix)+4],
		Capabilities: names, Applications: applications, CreatedAt: time.Now(), ExpiresAt: expires,
	}
	if err := a.database.SaveAPIKey(record); err != nil {
		return storage.APIKeyRecord{}, "", err
	}
	a.log.Infof("API key %q made for %s: %s", name, describe(user), strings.Join(names, ", "))
	return record, key, nil
}

// APIKeys are the keys of a user, newest first
func (a *Authenticator) APIKeys(userID string) ([]storage.APIKeyRecord, error) {
	return a.database.LoadAPIKeys(userID)
}

// DeleteAPIKey revokes a key of a user
func (a *Authenticator) DeleteAPIKey(userID string, id string) error {
	keys, err := a.database.LoadAPIKeys(userID)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if key.ID == id {
			a.log.Infof("API key %q revoked", key.Name)
			return a.database.DeleteAPIKeys(userID, id)
		}
	}
	return errNoKey
}

// IsNoKey tells whether an error is a key that is not there
func IsNoKey(err error) bool {
	return errors.Is(err, errNoKey)
}

// byAPIKey is who a key is: its user, restricted to the key; nil when the key is unknown or
// expired, or its user may not sign in
func (a *Authenticator) byAPIKey(value string) *Identity {
	if !strings.HasPrefix(value, keyPrefix) {
		return nil
	}
	hash := sha256.Sum256([]byte(value))
	key, err := a.database.LoadAPIKey(hash[:])
	if err != nil || key == nil {
		return nil
	}
	now := time.Now()
	if !key.ExpiresAt.IsZero() && now.After(key.ExpiresAt) {
		return nil
	}
	user, ok := a.users.ByID(key.UserID)
	if !ok || user.Disabled {
		return nil
	}
	role, ok := ParseRole(user.Role)
	if !ok {
		return nil
	}
	scopes := []Capability{}
	for _, capability := range key.Capabilities {
		scopes = append(scopes, Capability(capability))
	}
	// Its last use, to the minute: no write at every request
	if now.Sub(key.LastUsedAt) > time.Minute {
		a.database.TouchAPIKey(key.ID, now)
	}
	return &Identity{Who: "k:" + key.ID, Name: user.Name, Role: role, Scopes: scopes, Applications: key.Applications}
}

// keyMay tells whether an API key may send the request at all: the MCP server, the notes and the
// sessions (their handlers check its capabilities per application), who it is; the rest of Polo
// (the manager, its status, events and graphs) with manager only
func keyMay(r *http.Request, identity *Identity) bool {
	path := r.URL.Path
	switch {
	case path == "/_polo_/mcp", path == "/_polo_/auth/me":
		return true
	case strings.HasPrefix(path, "/_polo_/api/notes/"), visitorNotesAPI.MatchString(path):
		return true
	case r.Method == http.MethodPost && (visitorNewSession.MatchString(path) || visitorConfirmAPI.MatchString(path) || visitorFetchAPI.MatchString(path)):
		return true
	case r.Method == http.MethodDelete && visitorSession.MatchString(path):
		return true
	case strings.HasPrefix(path, "/_polo_/api/account/") || strings.HasPrefix(path, "/_polo_/api/users"):
		// The account and the users are for people, signed in themselves
		return false
	}
	return identity.allows(Manager, "")
}
