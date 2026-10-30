package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
)

const testPassword = "correct horse battery"

func TestPasswordHashes(t *testing.T) {
	hash, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash = %s", hash)
	}
	if !checkPassword(hash, testPassword) || checkPassword(hash, testPassword+"!") {
		t.Fatal("checkPassword")
	}
	if needsRehash(hash) {
		t.Fatal("a hash of now needs a rehash")
	}
	// Made with other parameters: still checked, and made again
	older := "$argon2id$v=19$m=8192,t=1,p=1$" + strings.Join(strings.Split(hash, "$")[4:], "$")
	if !needsRehash(older) {
		t.Fatal("other parameters need no rehash")
	}
	for _, broken := range []string{"", "plain", "$2b$10$abcdefghijklmnopqrstuv", "$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=1,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5"} {
		if _, err := ParsePasswordHash(broken); err == nil {
			t.Errorf("%q parsed", broken)
		}
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("a short password was hashed")
	}
	if CheckPasswordRules(strings.Repeat("é", MinPasswordLength)) != nil {
		t.Fatal("characters are counted as bytes")
	}
}

type testAuth struct {
	*Authenticator
	db     storage.Database
	folder string
}

func newAuth(t *testing.T, db storage.Database, conf models.AuthConfiguration) *testAuth {
	t.Helper()
	if db == nil {
		db = storage.NewMemoryDB()
	}
	a, err := New(conf, db, logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	return &testAuth{Authenticator: a, db: db, folder: t.TempDir()}
}

// identity is who a request with that cookie is, through the middleware
func (a *testAuth) identity(cookie string) *Identity {
	var identity *Identity
	r := httptest.NewRequest(http.MethodGet, "/_polo_/api/status", nil)
	if cookie != "" {
		r.Header.Set("Cookie", CookieName+"="+cookie)
	}
	a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity = FromRequest(r)
	})).ServeHTTP(httptest.NewRecorder(), r)
	return identity
}

// post sends a form to Polo's sign-in routes, as the sign-in page does
func (a *testAuth) post(path string, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.Middleware(http.NotFoundHandler()).ServeHTTP(w, r)
	return w
}

func cookieOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c.Value
		}
	}
	t.Fatalf("no cookie: %d %s", w.Code, w.Body)
	return ""
}

func (a *testAuth) signInAs(t *testing.T, name string, password string) string {
	t.Helper()
	return cookieOf(t, a.post("/_polo_/auth/password", url.Values{"name": {name}, "password": {password}}))
}

func TestUsersSignInWithAPassword(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{})
	if a.Enabled() {
		t.Fatal("no user, and yet a sign-in")
	}
	user, err := a.Users().Create("simone", testPassword, Builder)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Enabled() {
		t.Fatal("a user, and no sign-in")
	}
	if a.identity("") != nil {
		t.Fatal("anonymous request identified")
	}
	for name, password := range map[string]string{"simone": "wrong password!", "nobody": testPassword} {
		if w := a.post("/_polo_/auth/password", url.Values{"name": {name}, "password": {password}}); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_password") {
			t.Fatalf("%s/%s: %d %s", name, password, w.Code, w.Body)
		}
	}
	// Names without regard to case
	cookie := a.signInAs(t, "Simone", testPassword)
	if identity := a.identity(cookie); identity == nil || identity.Name != "simone" || identity.Role != Builder {
		t.Fatalf("identity = %+v", identity)
	}

	// The role is the one of now
	a.Users().update(user.ID, func(u *storage.UserRecord) { u.Role = string(Viewer) })
	if identity := a.identity(cookie); identity == nil || identity.Role != Viewer {
		t.Fatalf("after the new role: %+v", identity)
	}
	// A new password signs out everywhere
	if _, err := a.Users().SetPassword(user.ID, "another long password"); err != nil {
		t.Fatal(err)
	}
	if a.identity(cookie) != nil {
		t.Fatal("the cookie of the old password still works")
	}
	cookie = a.signInAs(t, "simone", "another long password")
	// Disabled: out
	a.Users().update(user.ID, func(u *storage.UserRecord) { u.Disabled = true })
	if a.identity(cookie) != nil {
		t.Fatal("a disabled user's cookie works")
	}
	if w := a.post("/_polo_/auth/password", url.Values{"name": {"simone"}, "password": {"another long password"}}); w.Code != http.StatusUnauthorized {
		t.Fatalf("a disabled user signed in: %d", w.Code)
	}
}

func TestCookiesOutliveRestartsUntilEverybodyIsSignedOut(t *testing.T) {
	db := storage.NewMemoryDB()
	a := newAuth(t, db, models.AuthConfiguration{})
	a.Users().Create("simone", testPassword, Admin)
	cookie := a.signInAs(t, "simone", testPassword)

	// Another start, the same polo.db: the key is kept
	b := newAuth(t, db, models.AuthConfiguration{})
	if identity := b.identity(cookie); identity == nil || identity.Role != Admin {
		t.Fatalf("after a restart: %+v", identity)
	}
	if err := b.SignOutEverybody(); err != nil {
		t.Fatal(err)
	}
	if b.identity(cookie) != nil {
		t.Fatal("signed out everybody, and yet the cookie works")
	}
	if c := newAuth(t, db, models.AuthConfiguration{}); c.identity(cookie) != nil {
		t.Fatal("the cookie works again after a restart")
	}
	// A forged role or name does not pass
	fresh := b.signInAs(t, "simone", testPassword)
	if b.identity(fresh) == nil {
		t.Fatal("signing in again does not work")
	}
	other := newAuth(t, nil, models.AuthConfiguration{})
	other.Users().Create("simone", testPassword, Admin)
	if b.identity(other.signInAs(t, "simone", testPassword)) != nil {
		t.Fatal("the cookie of another Polo works")
	}
}

func TestTokenCookiesEndWithTheirToken(t *testing.T) {
	db := storage.NewMemoryDB()
	tokens := []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123"}, {Name: "guest", Token: "fedcba9876543210fedc", Role: "viewer"}}
	a := newAuth(t, db, models.AuthConfiguration{Tokens: tokens})
	ci := cookieOf(t, a.post("/_polo_/auth/token", url.Values{"token": {tokens[0].Token}}))
	guest := cookieOf(t, a.post("/_polo_/auth/token", url.Values{"token": {tokens[1].Token}}))
	if identity := a.identity(guest); identity == nil || identity.Name != "guest" || identity.Role != Viewer {
		t.Fatalf("guest = %+v", identity)
	}
	// ci's token changes: its cookie goes, guest's stays
	b := newAuth(t, db, models.AuthConfiguration{Tokens: []models.AuthToken{{Name: "ci", Token: "a new token, 16 or more"}, tokens[1]}})
	if b.identity(ci) != nil {
		t.Fatal("the cookie of a changed token works")
	}
	if b.identity(guest) == nil {
		t.Fatal("the cookie of a kept token is refused")
	}
}

var codePattern = regexp.MustCompile(`[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}`)

func TestTheSetupCodeCreatesTheFirstAdmin(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{})
	a.OfferSetup(a.folder, "http://127.0.0.1:8888")
	written, err := os.ReadFile(filepath.Join(a.folder, setupFile))
	code := codePattern.FindString(string(written))
	if err != nil || code == "" {
		t.Fatalf("setup code file: %q, %v", written, err)
	}
	// Open as before, until the setup
	if identity := a.identity(""); identity == nil || !identity.Role.Builds() {
		t.Fatalf("before the setup: %+v", identity)
	}
	setup := func(code string, name string, password string) *httptest.ResponseRecorder {
		return a.post(SetupPage, url.Values{"code": {code}, "name": {name}, "password": {password}, "public": {"true"}})
	}
	if w := setup("0000-0000-0000", "simone", testPassword); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_code") {
		t.Fatalf("wrong code: %d %s", w.Code, w.Body)
	}
	if w := setup(code, "simone", "short"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "weak_password") {
		t.Fatalf("short password: %d %s", w.Code, w.Body)
	}
	if w := setup(code, " ", testPassword); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_name") {
		t.Fatalf("no name: %d %s", w.Code, w.Body)
	}
	// Typed in lower case, without dashes: the same code
	w := setup(strings.ToLower(strings.ReplaceAll(code, "-", "")), "simone", testPassword)
	if identity := a.identity(cookieOf(t, w)); identity == nil || identity.Name != "simone" || identity.Role != Admin {
		t.Fatalf("the admin: %+v", identity)
	}
	if !a.Enabled() || a.identity("") != nil {
		t.Fatal("after the setup, Polo is still open")
	}
	if !a.VisitorsByDefault() {
		t.Fatal("the applications were to stay public")
	}
	if _, err := os.Stat(filepath.Join(a.folder, setupFile)); !os.IsNotExist(err) {
		t.Fatal("the setup code file is left")
	}
	if w := setup(code, "mallory", testPassword); w.Code != http.StatusConflict {
		t.Fatalf("a second setup: %d %s", w.Code, w.Body)
	}
	// The next start has an admin: no code, and the one left behind goes
	os.WriteFile(filepath.Join(a.folder, setupFile), []byte("old"), 0600)
	b := newAuth(t, a.db, models.AuthConfiguration{})
	b.OfferSetup(a.folder, "")
	if b.setupActive() || !b.VisitorsByDefault() {
		t.Fatalf("restarted: setup %v, public %v", b.setupActive(), b.VisitorsByDefault())
	}
	// It is the default of anonymous, until every application's roles say otherwise
	if capabilities, source := b.Explain(Anonymous, ""); source != FromSetup || len(capabilities) != 2 {
		t.Fatalf("anonymous after the setup: %v, from %s", capabilities, source)
	}
	b.SetGlobalRoles(models.Roles{"anonymous": {}})
	if capabilities, source := b.Explain(Anonymous, ""); source != FromGlobal || len(capabilities) != 0 {
		t.Fatalf("anonymous with roles: %v, from %s", capabilities, source)
	}
	if _, err := os.Stat(filepath.Join(a.folder, setupFile)); !os.IsNotExist(err) {
		t.Fatal("the setup code file is left")
	}
}

// Tokens and OIDC without an admin: the code is offered too, and they keep working
func TestTheSetupIsOfferedNextToTokens(t *testing.T) {
	a := newAuth(t, nil, models.AuthConfiguration{Tokens: []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123"}}})
	a.OfferSetup(a.folder, "")
	if !a.setupActive() {
		t.Fatal("no setup next to a builder token")
	}
	r := httptest.NewRequest(http.MethodGet, SetupPage, nil)
	w := httptest.NewRecorder()
	served := false
	a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { served = true })).ServeHTTP(w, r)
	if !served {
		t.Fatalf("the setup page asks for a sign-in: %d", w.Code)
	}
	admin := newAuth(t, nil, models.AuthConfiguration{Tokens: []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123", Role: "admin"}}})
	admin.OfferSetup(admin.folder, "")
	if admin.setupActive() {
		t.Fatal("a setup next to an admin token")
	}
}
