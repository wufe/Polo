package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
)

// The users of the configuration (global.auth.users) sign in as the users of polo.db, with the
// hashes a person wrote there (polo hash-password). polo.db wins on a name both have: an admin
// promotes a user of the configuration into polo.db (Promote), where they can be managed, and
// Polo removes them from the configuration file when it can write it.

type configuredUser struct {
	name string
	hash string
	role Role
}

// ref is what the cookies call the user (see credential)
func (u configuredUser) ref() string {
	return "y:" + strings.ToLower(u.name)
}

// stamp of a user of the configuration is their hash: another one in the file signs them out
func (u configuredUser) stamp() string {
	sum := sha256.Sum256([]byte(u.hash))
	return hex.EncodeToString(sum[:16])
}

// readConfiguredUsers checks global.auth.users: a name each, once, an argon2id hash, a role
func (a *Authenticator) readConfiguredUsers(users []models.AuthUser) error {
	seen := map[string]bool{}
	for i, u := range users {
		hash := secretValue(u.PasswordHash)
		if CheckNameRules(u.Name) != nil {
			return fmt.Errorf("global.auth.users[%d]: %s", i, ErrNameRules)
		}
		if seen[strings.ToLower(u.Name)] {
			return fmt.Errorf("global.auth.users[%d]: %s is there twice", i, u.Name)
		}
		seen[strings.ToLower(u.Name)] = true
		if _, err := ParsePasswordHash(hash); err != nil {
			return fmt.Errorf("global.auth.users[%d].password_hash: %s; polo hash-password makes one", i, err)
		}
		role, ok := ParseRole(u.Role)
		if !ok {
			return fmt.Errorf("global.auth.users[%d].role %q: use admin, builder or viewer", i, u.Role)
		}
		a.configured = append(a.configured, configuredUser{name: u.Name, hash: hash, role: role})
		if _, ok := a.users.ByName(u.Name); ok {
			a.log.Warnf("global.auth.users[%d]: %s is a user of polo.db too, which wins: remove it from the configuration", i, u.Name)
		}
	}
	return nil
}

// configuredUser is the user of the configuration with that name, unless polo.db has one
func (a *Authenticator) configuredUser(name string) (configuredUser, bool) {
	for _, u := range a.configured {
		if strings.EqualFold(u.name, name) {
			if _, shadowed := a.users.ByName(u.name); shadowed {
				return configuredUser{}, false
			}
			return u, true
		}
	}
	return configuredUser{}, false
}

// ConfiguredUser is a user of the configuration, as the admin page lists them
type ConfiguredUser struct {
	Name string
	Role Role
}

// ConfiguredUsers are the users of the configuration that polo.db does not have
func (a *Authenticator) ConfiguredUsers() []ConfiguredUser {
	users := []ConfiguredUser{}
	for _, u := range a.configured {
		if _, shadowed := a.users.ByName(u.name); !shadowed {
			users = append(users, ConfiguredUser{Name: u.name, Role: u.role})
		}
	}
	return users
}

// ConfigurationFile is the file that has global.auth.users ("" when none has a global section)
func (a *Authenticator) ConfigurationFile() string {
	return a.file
}

// WithConfigurationFile tells the authenticator which file has global.auth.users
func (a *Authenticator) WithConfigurationFile(file string) *Authenticator {
	a.file = file
	return a
}

// removeConfiguredUser removes a user from a configuration file (storage.RemoveConfiguredUser:
// the tests replace it)
var removeConfiguredUser = storage.RemoveConfiguredUser

// Promote copies a user of the configuration into polo.db, with their hash, role and cookies,
// then removes them from the configuration file; removed is false when the file could not be
// written (a person removes them, until then polo.db wins)
func (a *Authenticator) Promote(name string) (user storage.UserRecord, removed bool, err error) {
	configured, ok := a.configuredUser(name)
	if !ok {
		return storage.UserRecord{}, false, ErrNoUser
	}
	now := a.users.now()
	user = storage.UserRecord{
		// Their cookies name the user of the configuration, whom polo.db now hides: they sign in again
		ID: uuid.NewString(), Name: configured.name, PasswordHash: configured.hash, Role: string(configured.role),
		Stamp: newStamp(), CreatedAt: now, UpdatedAt: now,
	}
	if err := a.users.save(user); err != nil {
		return storage.UserRecord{}, false, err
	}
	a.log.Infof("%s promoted from the configuration to polo.db", describe(user))
	if a.file == "" {
		return user, false, nil
	}
	if err := removeConfiguredUser(a.file, configured.name); err != nil {
		a.log.Warnf("%s is in polo.db now, but could not be removed from %s: %s", configured.name, a.file, err)
		return user, false, nil
	}
	return user, true, nil
}
