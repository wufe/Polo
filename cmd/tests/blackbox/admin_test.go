//go:build !windows

package blackbox

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wufe/polo/internal/polotest"
)

// adminEnv is an open Polo whose first admin, simone, was created with the setup code
func adminEnv(t *testing.T) (*env, string) {
	t.Helper()
	e := startEnv(t, envOptions{})
	return e, becomeAdmin(t, e)
}

// becomeAdmin creates the first admin with the setup code, and returns its cookie
func becomeAdmin(t *testing.T, e *env) string {
	t.Helper()
	r := postForm(e, "/_polo_/auth/setup", url.Values{"code": {setupCode(t, e)}, "name": {"simone"}, "password": {adminPassword}})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d %s", r.StatusCode, r.Body)
	}
	return sessionCookie(t, r)
}

func passwordSignIn(t *testing.T, e *env, name string, password string) string {
	t.Helper()
	return sessionCookie(t, postForm(e, "/_polo_/auth/password", url.Values{"name": {name}, "password": {password}}))
}

func signedIn(e *env, cookie string) bool {
	return e.polo.Get("/_polo_/api/status", "Cookie", cookie).StatusCode == http.StatusOK
}

// reason is why Polo refused a request
func reason(r *polotest.Response) string {
	var body struct {
		Reason string `json:"reason"`
	}
	json.Unmarshal(r.Body, &body)
	return body.Reason
}

// Admins manage the users of polo.db: add, role, password, sign-out, deletion; never the last
// admin; and everybody signed out at once
func TestAdminsManageTheUsers(t *testing.T) {
	t.Parallel()
	fixedSince(t, "users are new in v2")
	e, admin := adminEnv(t)
	do := func(cookie string, method string, path string, body interface{}) *polotest.Response {
		return e.polo.Do(nil, method, path, body, "Cookie", cookie)
	}

	r := do(admin, http.MethodPost, "/_polo_/api/users", map[string]string{"name": "bob", "password": "a password for bob", "role": "builder"})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("add bob: %d %s", r.StatusCode, r.Body)
	}
	bobID := asObject(t, result(t, r))["id"].(string)
	for body, want := range map[string]string{
		`{"name":"BOB","password":"a password for bob","role":"viewer"}`: "name_taken",
		`{"name":"carol","password":"short","role":"viewer"}`:            "weak_password",
		`{"name":"carol","password":"a long password","role":"root"}`:    "invalid_role",
	} {
		if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/users", body, "Cookie", admin, "Content-Type", "application/json"); reason(r) != want {
			t.Errorf("%s: %d %s, want %s", body, r.StatusCode, r.Body, want)
		}
	}
	users := asObject(t, result(t, do(admin, http.MethodGet, "/_polo_/api/users", nil)))
	if list := asArray(t, users["users"]); len(list) != 2 || users["you"] == "" {
		t.Fatalf("users = %v", users)
	}

	// Builders do not manage the users
	bob := passwordSignIn(t, e, "bob", "a password for bob")
	if r := do(bob, http.MethodGet, "/_polo_/api/users", nil); r.StatusCode != http.StatusForbidden {
		t.Fatalf("a builder reads the users: %d", r.StatusCode)
	}
	// A new role counts at once, bob still signed in
	if r := do(admin, http.MethodPatch, "/_polo_/api/users/"+bobID, map[string]string{"role": "viewer"}); r.StatusCode != http.StatusOK {
		t.Fatalf("bob a viewer: %d %s", r.StatusCode, r.Body)
	}
	if me := asObject(t, result(t, e.polo.Get("/_polo_/auth/me", "Cookie", bob))); me["role"] != "viewer" || me["kind"] != "user" {
		t.Fatalf("bob = %v", me)
	}

	// Each browser is listed, and signed out alone
	laptop := passwordSignIn(t, e, "bob", "a password for bob")
	browsersOf := func(id string) []interface{} {
		for _, u := range asArray(t, asObject(t, result(t, do(admin, http.MethodGet, "/_polo_/api/users", nil)))["users"]) {
			if user := asObject(t, u); user["id"] == id {
				if user["lastSeenAt"] == nil {
					t.Fatalf("no last seen: %v", user)
				}
				return asArray(t, user["browsers"])
			}
		}
		t.Fatalf("no user %s", id)
		return nil
	}
	browsers := browsersOf(bobID)
	if len(browsers) != 2 {
		t.Fatalf("bob's browsers = %v", browsers)
	}
	if r := do(admin, http.MethodDelete, "/_polo_/api/users/"+bobID+"/sign-ins/"+asObject(t, browsers[0])["id"].(string), nil); r.StatusCode != http.StatusOK {
		t.Fatalf("sign a browser out: %d %s", r.StatusCode, r.Body)
	}
	if signedIn(e, bob) == signedIn(e, laptop) || len(browsersOf(bobID)) != 1 {
		t.Fatal("one browser signed out: both or neither are")
	}
	bob = passwordSignIn(t, e, "bob", "a password for bob")

	// A temporary password asks for one of their own at the sign-in
	r = do(admin, http.MethodPost, "/_polo_/api/users", map[string]interface{}{"name": "dora", "password": "a temporary password", "role": "viewer", "temporary": true})
	if dora := asObject(t, result(t, r)); dora["temporaryPassword"] != true || dora["createdBy"] != "simone" {
		t.Fatalf("dora = %v", dora)
	}
	if r := postForm(e, "/_polo_/auth/password", url.Values{"name": {"dora"}, "password": {"a temporary password"}}); r.StatusCode != http.StatusConflict || reason(r) != "password_change" {
		t.Fatalf("a temporary password: %d %s", r.StatusCode, r.Body)
	}
	r = postForm(e, "/_polo_/auth/password", url.Values{"name": {"dora"}, "password": {"a temporary password"}, "new_password": {"dora's own password"}})
	if !signedIn(e, sessionCookie(t, r)) {
		t.Fatal("dora is not signed in with her own password")
	}

	// The last admin stays
	simoneID := users["you"].(string)
	if r := do(admin, http.MethodPatch, "/_polo_/api/users/"+simoneID, map[string]string{"role": "builder"}); reason(r) != "last_admin" {
		t.Fatalf("demoting the last admin: %d %s", r.StatusCode, r.Body)
	}
	if r := do(admin, http.MethodPatch, "/_polo_/api/users/"+simoneID, map[string]bool{"disabled": true}); reason(r) != "last_admin" {
		t.Fatalf("disabling the last admin: %d %s", r.StatusCode, r.Body)
	}
	if r := do(admin, http.MethodDelete, "/_polo_/api/users/"+simoneID, nil); reason(r) != "last_admin" {
		t.Fatalf("deleting the last admin: %d %s", r.StatusCode, r.Body)
	}

	// Bob changes his password: his other browsers are out, this one stays
	other := passwordSignIn(t, e, "bob", "a password for bob")
	if r := do(bob, http.MethodPost, "/_polo_/api/account/password", map[string]string{"current": "not it", "password": "bob's new password"}); reason(r) != "wrong_password" {
		t.Fatalf("a wrong current password: %d %s", r.StatusCode, r.Body)
	}
	r = do(bob, http.MethodPost, "/_polo_/api/account/password", map[string]string{"current": "a password for bob", "password": "bob's new password"})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("bob's new password: %d %s", r.StatusCode, r.Body)
	}
	if signedIn(e, other) || !signedIn(e, sessionCookie(t, r)) {
		t.Fatal("the new password: the other browser stays, or this one is out")
	}

	// Everybody out, the admin who asks excepted
	r = do(admin, http.MethodDelete, "/_polo_/api/sign-ins", nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("sign everybody out: %d %s", r.StatusCode, r.Body)
	}
	renewed := sessionCookie(t, r)
	if signedIn(e, admin) || signedIn(e, bob) || !signedIn(e, renewed) {
		t.Fatal("after signing everybody out")
	}
	if r := do(renewed, http.MethodDelete, "/_polo_/api/users/"+bobID, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("delete bob: %d %s", r.StatusCode, r.Body)
	}
	if r := postForm(e, "/_polo_/auth/password", url.Values{"name": {"bob"}, "password": {"bob's new password"}}); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a deleted user signs in: %d", r.StatusCode)
	}
}

// An admin promotes the users of the configuration into polo.db: Polo removes them from the file
func TestUsersOfTheConfigurationArePromoted(t *testing.T) {
	t.Parallel()
	fixedSince(t, "users are new in v2")
	hash := poloCommand(t, adminPassword+"\n", "hash-password")
	e := startEnv(t, envOptions{auth: []string{"Authorization", "Bearer " + builderToken}, globalExtra: []string{
		"auth:",
		"  tokens:",
		"    - name: ci",
		"      token: " + builderToken,
		"  users:",
		"    - name: simone",
		"      password_hash: " + hash,
		"      role: admin",
		"    - name: carol",
		"      password_hash: " + hash,
	}})
	admin := passwordSignIn(t, e, "simone", adminPassword)
	users := asObject(t, result(t, e.polo.Get("/_polo_/api/users", "Cookie", admin)))
	if configured := asArray(t, users["configured"]); len(configured) != 2 || !strings.HasSuffix(users["configurationFile"].(string), "polo.yml") {
		t.Fatalf("users = %v", users)
	}

	promoted := asObject(t, result(t, e.polo.Do(nil, http.MethodPost, "/_polo_/api/configured-users/carol/promote", nil, "Cookie", admin)))
	if promoted["removed"] != true {
		t.Fatalf("promoted = %v", promoted)
	}
	file := filepath.Join(e.polo.Home, "polo.yml")
	if content, _ := os.ReadFile(file); strings.Contains(string(content), "carol") || !strings.Contains(string(content), "simone") {
		t.Fatalf("polo.yml after the promotion:\n%s", content)
	}
	if me := asObject(t, result(t, e.polo.Get("/_polo_/auth/me", "Cookie", passwordSignIn(t, e, "carol", adminPassword)))); me["kind"] != "user" {
		t.Fatalf("carol = %v", me)
	}

	// Promoting oneself: still signed in, as the user of polo.db
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/configured-users/simone/promote", nil, "Cookie", admin)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("promote simone: %d %s", r.StatusCode, r.Body)
	}
	if me := asObject(t, result(t, e.polo.Get("/_polo_/auth/me", "Cookie", sessionCookie(t, r)))); me["kind"] != "user" || me["role"] != "admin" {
		t.Fatalf("simone = %v", me)
	}
	if content, _ := os.ReadFile(file); strings.Contains(string(content), "users") {
		t.Fatalf("polo.yml after the last promotion:\n%s", content)
	}
}

// A user makes API keys for machines: a key acts as them, restricted to its capabilities (the
// MCP tools and the REST API check them per application), and the rest of Polo needs manager
func TestAPIKeysActAsTheirUser(t *testing.T) {
	t.Parallel()
	fixedSince(t, "API keys are new in v2")
	e := startEnv(t, envOptions{globalExtra: []string{"mcp:", "  enabled: true"}})
	r := postForm(e, "/_polo_/auth/setup", url.Values{"code": {setupCode(t, e)}, "name": {"simone"}, "password": {adminPassword}})
	admin := sessionCookie(t, r)
	makeKey := func(capabilities ...string) string {
		t.Helper()
		r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/account/keys",
			map[string]interface{}{"name": "agent", "capabilities": capabilities, "applications": []string{}}, "Cookie", admin)
		key, _ := asObject(t, result(t, r))["key"].(string)
		if r.StatusCode != http.StatusOK || !strings.HasPrefix(key, "polo_") {
			t.Fatalf("making a key: %d %s", r.StatusCode, r.Body)
		}
		return "Bearer " + key
	}
	reader := makeKey("read_notes")

	e.auth = []string{"Cookie", admin}
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	r = e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/"+uuid+"/notes", noteInput("Bigger title", "h1"), "Cookie", admin)
	id := asObject(t, result(t, r))["id"].(string)

	if text, isError := e.toolText("list_notes", object{}, "Authorization", reader); isError || !strings.Contains(text, "Bigger title") {
		t.Fatalf("list_notes with read_notes: %q", text)
	}
	if text, isError := e.toolText("resolve_note", object{"id": id}, "Authorization", reader); !isError || !strings.Contains(text, "resolve_notes") {
		t.Fatalf("resolve_note without resolve_notes: %q", text)
	}
	if r := e.polo.Get("/_polo_/api/status", "Authorization", reader); r.StatusCode != http.StatusForbidden {
		t.Fatalf("the status without manager: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil, "Authorization", reader); r.StatusCode != http.StatusForbidden {
		t.Fatalf("stopping a session without build: %d", r.StatusCode)
	}

	resolver := makeKey("read_notes", "resolve_notes", "reply_notes", "manager")
	if text, isError := e.toolText("resolve_note", object{"id": id, "reply": "Done"}, "Authorization", resolver); isError {
		t.Fatalf("resolve_note with resolve_notes: %q", text)
	}
	if r := e.polo.Get("/_polo_/api/status", "Authorization", resolver); r.StatusCode != http.StatusOK {
		t.Fatalf("the status with manager: %d", r.StatusCode)
	}

	keys := asObject(t, result(t, e.polo.Get("/_polo_/api/account/keys", "Cookie", admin)))
	list := asArray(t, keys["keys"])
	if len(list) != 2 || asObject(t, list[0])["lastUsedAt"] == nil {
		t.Fatalf("the keys = %v", keys)
	}
	readerID := asObject(t, list[1])["id"].(string)
	// Shown again to their user, never to a key
	if keys["mcp"] != true || asObject(t, list[1])["kept"] != true {
		t.Fatalf("mcp and kept: %v", keys)
	}
	shown := asObject(t, result(t, e.polo.Get("/_polo_/api/account/keys/"+readerID+"/key", "Cookie", admin)))
	if key, _ := shown["key"].(string); "Bearer "+key != reader {
		t.Fatalf("the key shown again: %v", shown)
	}
	if r := e.polo.Get("/_polo_/api/account/keys/"+readerID+"/key", "Authorization", resolver); r.StatusCode != http.StatusForbidden {
		t.Fatalf("a key showing a key: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/account/keys/"+readerID, nil, "Cookie", admin); r.StatusCode != http.StatusOK {
		t.Fatalf("revoking: %d %s", r.StatusCode, r.Body)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", object{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, "Authorization", reader,
		"Accept", "application/json, text/event-stream"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a revoked key: %d", r.StatusCode)
	}
}
