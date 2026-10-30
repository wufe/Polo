package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wufe/polo/pkg/storage"
)

// While Polo has no admin, it prints a code in its log (and writes it in Polo's folder, for
// when the log has rotated): whoever reads it creates the first admin at /_polo_/auth/setup.
// Both places are for whoever runs Polo only: behind a proxy on the same host every request
// comes from 127.0.0.1, so "from this machine" would guard nothing. A new code at each start;
// a Polo open to everybody (no user, no global.auth) stays open until it is used.

const (
	// SetupPage is where the first admin is created (the manager app; POST: setupAdmin)
	SetupPage = "/_polo_/auth/setup"
	// setupFile is the code, in Polo's folder
	setupFile = "setup-code"
	// visitorsKey, in polo.db, is the setup's choice to keep a Polo that was open open to the
	// visitors: the default of anonymous is then use and watch (setupVisitors). The key keeps the
	// name it was written with
	visitorsKey = "public_sessions"
)

// codeAlphabet is Crockford's base32: no I, L, O, U
const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

type setupCode struct {
	mutex sync.Mutex
	hash  *[32]byte
	file  string
}

// newSetupCode is 12 characters of codeAlphabet in three groups: 60 bits
func newSetupCode() string {
	b := make([]byte, 12)
	rand.Read(b)
	code := make([]byte, 0, 14)
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			code = append(code, '-')
		}
		code = append(code, codeAlphabet[int(c)%len(codeAlphabet)])
	}
	return string(code)
}

// normalizeCode reads a code as typed: any case, with or without its dashes and spaces, O for
// 0, I and L for 1
func normalizeCode(code string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '-', ' ':
			return -1
		case 'O':
			return '0'
		case 'I', 'L':
			return '1'
		}
		return r
	}, strings.ToUpper(code))
}

// admins is how many admins may sign in: users (of polo.db and of the configuration), and
// tokens with the role
func (a *Authenticator) admins() int {
	admins := a.users.Admins()
	for _, t := range a.tokens {
		if t.role == Admin {
			admins++
		}
	}
	for _, user := range a.ConfiguredUsers() {
		if user.Role == Admin {
			admins++
		}
	}
	return admins
}

// OfferSetup prints a setup code when Polo has no admin, and writes it in folder; with an admin,
// it removes a code left there
func (a *Authenticator) OfferSetup(folder string, publicURL string) {
	a.setup.mutex.Lock()
	defer a.setup.mutex.Unlock()
	file := filepath.Join(folder, setupFile)
	if a.admins() > 0 {
		os.Remove(file)
		return
	}
	code := newSetupCode()
	hash := sha256.Sum256([]byte(normalizeCode(code)))
	a.setup.hash, a.setup.file = &hash, file
	if err := os.WriteFile(file, []byte(code+"\n"), 0600); err != nil {
		a.log.Warnf("Could not write the setup code in %s: %s", file, err)
	}
	a.log.Infof("No admin yet: create one at %s%s with the code %s (also in %s)", strings.TrimSuffix(publicURL, "/"), SetupPage, code, file)
}

// setupActive tells whether a setup code waits to be used
func (a *Authenticator) setupActive() bool {
	a.setup.mutex.Lock()
	defer a.setup.mutex.Unlock()
	return a.setup.hash != nil && a.admins() == 0
}

// setupAdmin is POST /_polo_/auth/setup (code, name, password; public: "true" to keep the
// applications open to visitors): it creates the first admin, and signs them in. JSON answers,
// failures as codes.
func (a *Authenticator) setupAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	fail := func(status int, reason string) {
		writeJSON(w, status, map[string]string{"message": "Setup failed", "reason": reason})
	}
	address := a.address(r)
	if wait := a.limits.wait(address, "setup"); wait > 0 {
		a.limited(w, r, wait, "", true)
		return
	}
	a.setup.mutex.Lock()
	defer a.setup.mutex.Unlock()
	// An admin made meanwhile (polo users add) ends the setup
	if a.setup.hash == nil || a.admins() > 0 {
		fail(http.StatusConflict, "done")
		return
	}
	given := sha256.Sum256([]byte(normalizeCode(r.PostFormValue("code"))))
	if subtle.ConstantTimeCompare(given[:], a.setup.hash[:]) != 1 {
		a.limits.failed(address, "setup")
		a.log.Warnf("Setup: a wrong code from %s", address)
		fail(http.StatusUnauthorized, "invalid_code")
		return
	}
	a.limits.succeeded(address, "setup")
	name, password := strings.TrimSpace(r.PostFormValue("name")), r.PostFormValue("password")
	if CheckNameRules(name) != nil {
		fail(http.StatusBadRequest, "invalid_name")
		return
	}
	if CheckPasswordRules(password) != nil {
		fail(http.StatusBadRequest, "weak_password")
		return
	}
	user, err := a.users.Create(name, password, Admin)
	if errors.Is(err, storage.ErrNameTaken) {
		fail(http.StatusConflict, "name_taken")
		return
	}
	if err != nil {
		a.log.Errorf("Setup: could not create the admin: %s", err)
		fail(http.StatusInternalServerError, "failed")
		return
	}
	a.setup.hash = nil
	os.Remove(a.setup.file)
	if r.PostFormValue("public") == "true" {
		if err := a.database.SaveKey(visitorsKey, []byte("true")); err != nil {
			a.log.Errorf("Setup: could not keep the applications open to the visitors: %s", err)
		}
		a.visitors.Store(true)
	}
	a.log.Infof("Admin %s created: from now on Polo asks for a sign-in", user.Name)
	if err := a.signIn(w, r, &Identity{Who: userRef(user), Name: user.Name, Role: Admin}, user.Stamp); err != nil {
		fail(http.StatusInternalServerError, "failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"message": "Ok", "result": map[string]string{"next": "/_polo_/"}})
}
