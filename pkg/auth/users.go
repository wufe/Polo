package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/storage"
)

// usersTTL is how long the users read from polo.db are trusted: Polo's own changes count at
// once, the ones of another process (the subcommands) after this
const usersTTL = 10 * time.Second

// Users are the people who sign in with a name and a password, kept in polo.db
type Users struct {
	database storage.Database
	now      func() time.Time

	mutex  sync.RWMutex
	byID   map[string]storage.UserRecord
	loaded time.Time
}

func NewUsers(database storage.Database) *Users {
	return &Users{database: database, now: time.Now}
}

var (
	ErrNameRules = errors.New("a name has 1 to 64 characters, none of them a control character, and no spaces around")
	ErrNoUser    = errors.New("no such user")
	ErrNoSignIn  = errors.New("no such sign-in")
)

// CheckNameRules tells whether a name may be a user's
func CheckNameRules(name string) error {
	if name == "" || len([]rune(name)) > 64 || strings.TrimSpace(name) != name {
		return ErrNameRules
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrNameRules
		}
	}
	return nil
}

// newStamp is a stamp for a user: a new one signs them out everywhere
func newStamp() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// all returns the users by ID, read again from polo.db once they are older than usersTTL
func (u *Users) all() map[string]storage.UserRecord {
	u.mutex.RLock()
	users, fresh := u.byID, u.byID != nil && u.now().Sub(u.loaded) < usersTTL
	u.mutex.RUnlock()
	if fresh {
		return users
	}
	u.mutex.Lock()
	defer u.mutex.Unlock()
	records, err := u.database.LoadUsers()
	if err != nil {
		// The users of before, rather than nobody: polo.db may be busy for a moment
		if u.byID != nil {
			return u.byID
		}
		return map[string]storage.UserRecord{}
	}
	u.byID = map[string]storage.UserRecord{}
	for _, record := range records {
		u.byID[record.ID] = record
	}
	u.loaded = u.now()
	return u.byID
}

// List returns the users, by name
func (u *Users) List() []storage.UserRecord {
	records, err := u.database.LoadUsers()
	if err != nil {
		records = []storage.UserRecord{}
		for _, record := range u.all() {
			records = append(records, record)
		}
	}
	return records
}

// ByID returns a user
func (u *Users) ByID(id string) (storage.UserRecord, bool) {
	user, ok := u.all()[id]
	return user, ok
}

// ByName returns the user with that name, without regard to case
func (u *Users) ByName(name string) (storage.UserRecord, bool) {
	for _, user := range u.all() {
		if strings.EqualFold(user.Name, name) {
			return user, true
		}
	}
	return storage.UserRecord{}, false
}

// Count is how many users there are
func (u *Users) Count() int {
	return len(u.all())
}

// Admins is how many users are admins and may sign in
func (u *Users) Admins() int {
	admins := 0
	for _, user := range u.all() {
		if user.Role == string(Admin) && !user.Disabled {
			admins++
		}
	}
	return admins
}

// Create adds a user with a password
func (u *Users) Create(name string, password string, role Role) (storage.UserRecord, error) {
	return u.create(name, password, role, func(*storage.UserRecord) {})
}

// create adds a user with a password, and what details says of them
func (u *Users) create(name string, password string, role Role, details func(user *storage.UserRecord)) (storage.UserRecord, error) {
	if err := CheckNameRules(name); err != nil {
		return storage.UserRecord{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return storage.UserRecord{}, err
	}
	now := u.now()
	user := storage.UserRecord{ID: uuid.NewString(), Name: name, PasswordHash: hash, Role: string(role), Stamp: newStamp(), CreatedAt: now, UpdatedAt: now, PasswordChangedAt: now}
	details(&user)
	return user, u.save(user)
}

// SetPassword gives a user a password of their own, which signs them out everywhere
func (u *Users) SetPassword(id string, password string) (storage.UserRecord, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return storage.UserRecord{}, err
	}
	return u.update(id, func(user *storage.UserRecord) {
		user.PasswordHash = hash
		user.PasswordChangedAt = u.now()
		user.TemporaryPassword = false
		user.Stamp = newStamp()
	})
}

// rehash keeps a password hashed with Polo's parameters of now, its user still signed in
func (u *Users) rehash(id string, password string) {
	if hash, err := HashPassword(password); err == nil {
		u.update(id, func(user *storage.UserRecord) { user.PasswordHash = hash })
	}
}

// update changes a user and saves it
func (u *Users) update(id string, change func(user *storage.UserRecord)) (storage.UserRecord, error) {
	user, ok := u.ByID(id)
	if !ok {
		return storage.UserRecord{}, ErrNoUser
	}
	change(&user)
	user.UpdatedAt = u.now()
	return user, u.save(user)
}

func (u *Users) save(user storage.UserRecord) error {
	if err := u.database.SaveUser(user); err != nil {
		return err
	}
	u.forget()
	return nil
}

// Delete removes a user
func (u *Users) Delete(id string) error {
	if err := u.database.DeleteUser(id); err != nil {
		return err
	}
	u.forget()
	return nil
}

// forget has the users read again, with a change of Polo's
func (u *Users) forget() {
	u.mutex.Lock()
	u.byID = nil
	u.mutex.Unlock()
}

// describe is how a user is named in the log
func describe(user storage.UserRecord) string {
	return fmt.Sprintf("%s (%s)", user.Name, user.Role)
}
