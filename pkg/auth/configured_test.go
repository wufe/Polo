package auth

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
)

func configuredAuth(t *testing.T, db storage.Database, users ...models.AuthUser) *testAuth {
	t.Helper()
	return newAuth(t, db, models.AuthConfiguration{Users: users})
}

func TestUsersOfTheConfigurationSignIn(t *testing.T) {
	hash, _ := HashPassword(testPassword)
	db := storage.NewMemoryDB()
	a := configuredAuth(t, db, models.AuthUser{Name: "simone", PasswordHash: hash, Role: "admin"})
	if !a.Enabled() || a.admins() != 1 {
		t.Fatalf("enabled %v, admins %d", a.Enabled(), a.admins())
	}
	if w := a.post("/_polo_/auth/password", url.Values{"name": {"simone"}, "password": {"wrong password!"}}); w.Code != 401 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	cookie := a.signInAs(t, "SIMONE", testPassword)
	if identity := a.identity(cookie); identity == nil || identity.Name != "simone" || identity.Role != Admin {
		t.Fatalf("identity = %+v", identity)
	}
	// Another hash in the configuration: signed out
	other, _ := HashPassword("another long password")
	if configuredAuth(t, db, models.AuthUser{Name: "simone", PasswordHash: other, Role: "admin"}).identity(cookie) != nil {
		t.Fatal("the cookie outlived the hash")
	}
	// The same name in polo.db: polo.db wins
	a.Users().Create("simone", "the password of polo.db", Viewer)
	if a.identity(cookie) != nil {
		t.Fatal("the user of the configuration still signs in over polo.db's")
	}
	if identity := a.identity(a.signInAs(t, "simone", "the password of polo.db")); identity == nil || identity.Role != Viewer {
		t.Fatalf("polo.db's user = %+v", identity)
	}
	if len(a.ConfiguredUsers()) != 0 {
		t.Fatalf("configured users = %v", a.ConfiguredUsers())
	}
}

func TestBrokenUsersOfTheConfigurationAreRefused(t *testing.T) {
	hash, _ := HashPassword(testPassword)
	for name, users := range map[string][]models.AuthUser{
		"no name":   {{PasswordHash: hash}},
		"twice":     {{Name: "a", PasswordHash: hash}, {Name: "A", PasswordHash: hash}},
		"plaintext": {{Name: "a", PasswordHash: testPassword}},
		"role":      {{Name: "a", PasswordHash: hash, Role: "root"}},
	} {
		if _, err := New(models.AuthConfiguration{Users: users}, storage.NewMemoryDB(), logging.Discard()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPromotedUsersMoveToPoloDB(t *testing.T) {
	hash, _ := HashPassword(testPassword)
	a := configuredAuth(t, nil, models.AuthUser{Name: "simone", PasswordHash: hash, Role: "admin"}, models.AuthUser{Name: "bob", PasswordHash: hash})
	removedFrom := ""
	removeConfiguredUser = func(file string, name string) error {
		removedFrom = file + ":" + name
		if name == "bob" {
			return errors.New("read-only")
		}
		return nil
	}
	t.Cleanup(func() { removeConfiguredUser = storage.RemoveConfiguredUser })
	a.WithConfigurationFile("/etc/polo/polo.yml")
	before := a.signInAs(t, "simone", testPassword)

	user, removed, err := a.Promote("Simone")
	if err != nil || !removed || removedFrom != "/etc/polo/polo.yml:simone" {
		t.Fatalf("promote: %+v %v %v (%s)", user, removed, err, removedFrom)
	}
	if user.Name != "simone" || user.Role != "admin" || user.PasswordHash != hash {
		t.Fatalf("promoted user = %+v", user)
	}
	// The same password, now from polo.db; the cookie of the configuration's user is done
	if identity := a.identity(a.signInAs(t, "simone", testPassword)); identity == nil || !strings.HasPrefix(identity.Who, "u:") {
		t.Fatalf("after the promotion: %+v", identity)
	}
	if a.identity(before) != nil {
		t.Fatal("the configuration's cookie outlived the promotion")
	}
	if _, removed, err := a.Promote("bob"); err != nil || removed {
		t.Fatalf("promoting from a read-only file: removed %v, %v", removed, err)
	}
	if _, _, err := a.Promote("nobody"); !errors.Is(err, ErrNoUser) {
		t.Fatalf("promoting nobody: %v", err)
	}
	if len(a.ConfiguredUsers()) != 0 || a.Users().Count() != 2 {
		t.Fatalf("configured %v, polo.db %d", a.ConfiguredUsers(), a.Users().Count())
	}
}
