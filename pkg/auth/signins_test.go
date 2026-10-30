package auth

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
)

// Each browser is a sign-in of its own: signed out alone, kept across restarts, gone with a new
// password; a cookie made before Polo kept them works until it expires
func TestBrowsersAreSignedOutOneByOne(t *testing.T) {
	db := storage.NewMemoryDB()
	a := newAuth(t, db, models.AuthConfiguration{})
	user, _ := a.Users().Create("simone", testPassword, Admin)
	first := a.signInAs(t, "simone", testPassword)
	second := a.signInAs(t, "simone", testPassword)
	if browsers := a.SignInsOf(user); len(browsers) != 2 {
		t.Fatalf("browsers = %+v", browsers)
	}
	if err := a.SignOutBrowser(user, a.identity(first).SignIn); err != nil {
		t.Fatal(err)
	}
	if a.identity(first) != nil {
		t.Fatal("the browser signed out still works")
	}
	if a.identity(second) == nil {
		t.Fatal("the other browser was signed out too")
	}
	if err := a.SignOutBrowser(user, "nothing"); err != ErrNoSignIn {
		t.Fatalf("an unknown browser: %v", err)
	}

	b := newAuth(t, db, models.AuthConfiguration{})
	if b.identity(second) == nil || b.identity(first) != nil || len(b.SignInsOf(user)) != 1 {
		t.Fatal("the sign-ins are not kept across a restart")
	}
	if _, err := b.Users().SetPassword(user.ID, "another long password"); err != nil {
		t.Fatal(err)
	}
	user, _ = b.Users().ByID(user.ID)
	b.PruneSignIns()
	if browsers := b.SignInsOf(user); len(browsers) != 0 || b.identity(second) != nil {
		t.Fatalf("a new password leaves %+v", browsers)
	}
	before, _ := b.ticket(&Identity{Who: userRef(user), Name: user.Name, Role: Admin}, user.Stamp, "")
	if b.identity(before) == nil {
		t.Fatal("a cookie made before the sign-ins were kept is refused")
	}
}

// A temporary password signs in only with a password of the user's own
func TestTemporaryPasswordsAreReplacedAtTheSignIn(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{})
	a.CreateUser("simone", testPassword, Admin, false, "")
	bob, err := a.CreateUser("bob", "a temporary password", Builder, true, "simone")
	if err != nil || !bob.TemporaryPassword || bob.CreatedBy != "simone" || bob.PasswordChangedAt.IsZero() {
		t.Fatalf("bob = %+v, %v", bob, err)
	}
	// As polo.db keeps them
	a.Users().forget()
	if kept, _ := a.Users().ByID(bob.ID); !kept.TemporaryPassword || kept.CreatedBy != "simone" {
		t.Fatalf("polo.db keeps %+v", kept)
	}
	signIn := func(newPassword string) (int, string) {
		form := url.Values{"name": {"bob"}, "password": {"a temporary password"}}
		if newPassword != "" {
			form.Set("new_password", newPassword)
		}
		w := a.post("/_polo_/auth/password", form)
		return w.Code, w.Body.String()
	}
	for newPassword, want := range map[string]string{"": "password_change", "short": "weak_password", "a temporary password": "same_password"} {
		if code, body := signIn(newPassword); code == http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("%q: %d %s", newPassword, code, body)
		}
	}
	if code, body := signIn("bob's own password"); code != http.StatusOK {
		t.Fatalf("a new password: %d %s", code, body)
	}
	if bob, _ = a.Users().ByID(bob.ID); bob.TemporaryPassword {
		t.Fatal("the password is still temporary")
	}
	a.signInAs(t, "bob", "bob's own password")
	if w := a.post("/_polo_/auth/password", url.Values{"name": {"bob"}, "password": {"a temporary password"}}); w.Code != http.StatusUnauthorized {
		t.Fatalf("the temporary password still signs in: %d", w.Code)
	}
}

// A new role counts at once; a password set by an admin signs out when asked, a disabled user always
func TestUserChangesSignOutWhenTheySay(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{})
	a.CreateUser("simone", testPassword, Admin, false, "")
	bob, _ := a.CreateUser("bob", testPassword, Builder, false, "")
	cookie := a.signInAs(t, "bob", testPassword)
	viewer := Viewer
	a.UpdateUser(bob.ID, UserChange{Role: &viewer})
	if identity := a.identity(cookie); identity == nil || identity.Role != Viewer {
		t.Fatalf("after a new role: %+v", identity)
	}
	password := "a new password for bob"
	a.UpdateUser(bob.ID, UserChange{Password: &password})
	if a.identity(cookie) == nil {
		t.Fatal("a new password signed bob out, unasked")
	}
	a.UpdateUser(bob.ID, UserChange{Password: &password, SignOut: true})
	if a.identity(cookie) != nil {
		t.Fatal("a new password did not sign bob out")
	}
	cookie = a.signInAs(t, "bob", password)
	disabled, enabled := true, false
	if bob, _ = a.UpdateUser(bob.ID, UserChange{Disabled: &disabled}); bob.DisabledAt.IsZero() || a.identity(cookie) != nil {
		t.Fatalf("disabled: %+v", bob)
	}
	if bob, _ = a.UpdateUser(bob.ID, UserChange{Disabled: &enabled}); !bob.DisabledAt.IsZero() || a.identity(cookie) != nil {
		t.Fatalf("enabled again: %+v", bob)
	}
}
