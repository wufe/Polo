package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/wufe/polo/pkg/storage"
)

// What admins do with the users (the admin page, pkg/http/rest/users.go), and what a user does
// with their own account. Polo never lets the last admin go: deleting, demoting or disabling
// the only admin who may sign in is refused, so that somebody can always manage Polo.

var (
	ErrLastAdmin     = errors.New("the last admin stays an admin: make another one first")
	ErrNotAUser      = errors.New("only the users of polo.db have a password to change here")
	ErrWrongPassword = errors.New("that is not the current password")
)

// UserChange is a change of a user; what is nil stays as it is
type UserChange struct {
	Role     *Role
	Disabled *bool
	Password *string
	// Temporary: the password is the admin's, the user chooses another at their next sign-in
	Temporary bool
	// SignOut signs them out everywhere with the new password (a disabled user always is)
	SignOut bool
}

// CreateUser adds a user to polo.db, by an admin (createdBy, their name); a name of the
// configuration is taken (promote it instead). A temporary password is changed at the first sign-in
func (a *Authenticator) CreateUser(name string, password string, role Role, temporary bool, createdBy string) (storage.UserRecord, error) {
	a.adminMutex.Lock()
	defer a.adminMutex.Unlock()
	if _, ok := a.configuredUser(name); ok {
		return storage.UserRecord{}, storage.ErrNameTaken
	}
	user, err := a.users.create(name, password, role, func(u *storage.UserRecord) {
		u.TemporaryPassword = temporary
		u.CreatedBy = createdBy
	})
	if err == nil {
		a.log.Infof("User %s added", describe(user))
	}
	return user, err
}

// UpdateUser changes a user: a new role counts at once (it is read at each request), a disabled
// user is signed out everywhere, and so is one with a new password when the change says so
func (a *Authenticator) UpdateUser(id string, change UserChange) (storage.UserRecord, error) {
	a.adminMutex.Lock()
	defer a.adminMutex.Unlock()
	user, ok := a.users.ByID(id)
	if !ok {
		return storage.UserRecord{}, ErrNoUser
	}
	leaves := (change.Role != nil && *change.Role != Admin) || (change.Disabled != nil && *change.Disabled)
	if user.Role == string(Admin) && !user.Disabled && leaves && a.admins() <= 1 {
		return storage.UserRecord{}, ErrLastAdmin
	}
	hash := ""
	if change.Password != nil {
		var err error
		if hash, err = HashPassword(*change.Password); err != nil {
			return storage.UserRecord{}, err
		}
	}
	signedOut := false
	updated, err := a.users.update(id, func(u *storage.UserRecord) {
		if change.Role != nil {
			u.Role = string(*change.Role)
		}
		if change.Disabled != nil && *change.Disabled != u.Disabled {
			u.Disabled = *change.Disabled
			u.DisabledAt = time.Time{}
			if u.Disabled {
				u.DisabledAt = time.Now()
				u.Stamp = newStamp()
				signedOut = true
			}
		}
		if change.Password != nil {
			u.PasswordHash = hash
			u.PasswordChangedAt = time.Now()
			u.TemporaryPassword = change.Temporary
			if change.SignOut {
				u.Stamp = newStamp()
				signedOut = true
			}
		}
	})
	if err == nil {
		if signedOut {
			a.PruneSignIns()
			a.log.Infof("User %s changed, and signed out", describe(updated))
		} else {
			a.log.Infof("User %s changed", describe(updated))
		}
	}
	return updated, err
}

// DeleteUser removes a user of polo.db
func (a *Authenticator) DeleteUser(id string) error {
	a.adminMutex.Lock()
	defer a.adminMutex.Unlock()
	user, ok := a.users.ByID(id)
	if !ok {
		return ErrNoUser
	}
	if user.Role == string(Admin) && !user.Disabled && a.admins() <= 1 {
		return ErrLastAdmin
	}
	if err := a.users.Delete(id); err != nil {
		return err
	}
	// Their keys end with them
	a.database.DeleteAPIKeys(id)
	a.log.Infof("User %s deleted", describe(user))
	return nil
}

// SignOutUser signs a user out everywhere
func (a *Authenticator) SignOutUser(id string) error {
	user, err := a.users.update(id, func(u *storage.UserRecord) { u.Stamp = newStamp() })
	if err == nil {
		a.PruneSignIns()
		a.log.Infof("User %s signed out", describe(user))
	}
	return err
}

// StaySignedIn signs the browser of the request in again, with the keys of now: the admin who
// signs everybody out stays
func (a *Authenticator) StaySignedIn(w http.ResponseWriter, r *http.Request) {
	identity := FromRequest(r)
	if identity == nil || identity.Who == "" {
		return
	}
	// A cookie still good stays (a browser without one asked with a token)
	if _, err := r.Cookie(CookieName); err != nil || a.fromRequestCookie(r) != nil {
		return
	}
	if fresh, stamp := a.credential(identity.Who); fresh != nil {
		a.setSignIn(w, r, fresh, stamp)
	}
}

// StaySignedInAs signs the browser of the request in as a user of polo.db: the admin who promotes
// themselves from the configuration
func (a *Authenticator) StaySignedInAs(w http.ResponseWriter, r *http.Request, user storage.UserRecord) {
	if role, ok := ParseRole(user.Role); ok {
		a.setSignIn(w, r, &Identity{Who: userRef(user), Name: user.Name, Role: role}, user.Stamp)
	}
}

// ChangePassword gives the user of the request a new password, if they know the current one:
// their other browsers are signed out, this one stays
func (a *Authenticator) ChangePassword(w http.ResponseWriter, r *http.Request, current string, password string) error {
	identity := FromRequest(r)
	if identity == nil || !strings.HasPrefix(identity.Who, "u:") {
		return ErrNotAUser
	}
	user, ok := a.users.ByID(strings.TrimPrefix(identity.Who, "u:"))
	if !ok {
		return ErrNotAUser
	}
	address := a.address(r)
	if a.limits.wait(address, user.Name) > 0 {
		return errTooMany
	}
	if !checkPassword(user.PasswordHash, current) {
		a.limits.failed(address, user.Name)
		return ErrWrongPassword
	}
	a.limits.succeeded(address, user.Name)
	updated, err := a.users.SetPassword(user.ID, password)
	if err != nil {
		return err
	}
	a.log.Infof("User %s changed their password", describe(updated))
	a.setSignIn(w, r, &Identity{Who: identity.Who, Name: updated.Name, Role: identity.Role}, updated.Stamp)
	return nil
}

var errTooMany = errors.New("too many attempts: wait a moment")

// IsTooMany tells whether an error is a wait asked for by the limits on attempts
func IsTooMany(err error) bool {
	return errors.Is(err, errTooMany)
}

// IsWeakPassword tells whether an error is a password the rules refuse
func IsWeakPassword(err error) bool {
	return errors.Is(err, errWeakPassword)
}

// setSignIn gives the browser a cookie, quietly (signIn logs a sign-in)
func (a *Authenticator) setSignIn(w http.ResponseWriter, r *http.Request, identity *Identity, stamp string) {
	if value, err := a.newSignIn(r, identity, stamp); err == nil {
		a.setCookie(w, r, CookieName, value, a.ttl)
	}
}

// Members are who has a role: people (the users of polo.db that are not disabled, and those of
// the configuration) and the tokens of the configuration; OIDC people are not known in advance
type Members struct {
	People int
	Tokens int
}

// MembersOf counts who has each role
func (a *Authenticator) MembersOf() map[Role]Members {
	members := map[Role]Members{}
	for _, user := range a.users.List() {
		if !user.Disabled {
			m := members[Role(user.Role)]
			m.People++
			members[Role(user.Role)] = m
		}
	}
	for _, user := range a.ConfiguredUsers() {
		m := members[user.Role]
		m.People++
		members[user.Role] = m
	}
	for _, t := range a.tokens {
		m := members[t.role]
		m.Tokens++
		members[t.role] = m
	}
	return members
}
