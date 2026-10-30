package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/models"
)

// keyAuth is an authenticator with two applications (app, and other where viewers may nothing)
func keyAuth(t *testing.T) *testAuth {
	a := newAuth(t, nil, models.AuthConfiguration{})
	a.WithApplications(func(name string, checkout string) (models.ApplicationConfiguration, bool) {
		switch name {
		case "app":
			return models.ApplicationConfiguration{}, true
		case "other":
			return models.ApplicationConfiguration{SharedConfiguration: models.SharedConfiguration{Roles: models.Roles{"viewer": {}}}}, true
		}
		return models.ApplicationConfiguration{}, false
	}, func() []string { return []string{"app", "other"} })
	return a
}

// bearer is who a request with that key is, and what it may reach, through the middleware
func (a *testAuth) bearer(key string, method string, path string) (*Identity, int) {
	var identity *Identity
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity = FromRequest(r)
	})).ServeHTTP(w, r)
	return identity, w.Code
}

func TestAPIKeysActAsTheirUserRestricted(t *testing.T) {
	a := keyAuth(t)
	viewer, _ := a.CreateUser("vera", testPassword, Viewer, false, "")
	// A viewer may not give what their role never has
	if _, _, err := a.CreateAPIKey(viewer.ID, "agent", []Capability{ResolveNotes}, nil, time.Time{}); !errors.Is(err, ErrKeyCapabilities) {
		t.Fatalf("a viewer's key that resolves: %v", err)
	}
	if _, _, err := a.CreateAPIKey(viewer.ID, "agent", []Capability{ReadNotes}, []string{"nope"}, time.Time{}); !errors.Is(err, ErrKeyApplication) {
		t.Fatalf("a key of an unknown application: %v", err)
	}
	record, key, err := a.CreateAPIKey(viewer.ID, "agent", []Capability{ReadNotes, Use}, nil, time.Time{})
	if err != nil || len(key) < 40 || record.Prefix != key[:9] {
		t.Fatalf("key %q, %+v, %v", key, record, err)
	}
	identity, code := a.bearer(key, http.MethodGet, "/_polo_/mcp")
	if code != http.StatusOK || identity == nil || identity.Name != "vera" || identity.Kind() != "key" {
		t.Fatalf("the key: %d %+v", code, identity)
	}
	// Its capabilities, where the role has them too
	for _, c := range []struct {
		application string
		capability  Capability
		want        bool
	}{
		{"app", ReadNotes, true}, {"app", Use, true},
		{"app", Watch, false},       // the role has it, the key not
		{"other", ReadNotes, false}, // the key has it, the role not there
	} {
		if got := a.Can(identity, c.application, "", c.capability); got != c.want {
			t.Errorf("%s in %s: %v, want %v", c.capability, c.application, got, c.want)
		}
	}
	// Without manager: not the rest of Polo
	if _, code := a.bearer(key, http.MethodGet, "/_polo_/api/status"); code != http.StatusForbidden {
		t.Fatalf("a key without manager reading the status: %d", code)
	}
	if _, code := a.bearer(key, http.MethodPost, "/_polo_/api/account/keys"); code != http.StatusForbidden {
		t.Fatalf("a key making keys: %d", code)
	}

	// An admin's key restricted to an application, with manager
	admin, _ := a.CreateUser("simone", testPassword, Admin, false, "")
	_, adminKey, _ := a.CreateAPIKey(admin.ID, "ci", []Capability{Build, Manager}, []string{"app"}, time.Time{})
	identity, code = a.bearer(adminKey, http.MethodGet, "/_polo_/api/status")
	if code != http.StatusOK || !a.Can(identity, "app", "", Build) || a.Can(identity, "other", "", Build) {
		t.Fatalf("an admin's key for app: %d", code)
	}
	if CanAdminister(httptest.NewRequest(http.MethodGet, "/", nil).WithContext(withIdentity(t.Context(), identity))) {
		t.Fatal("an admin's key administers")
	}

	// Ends: expired, disabled user, revoked, deleted user
	_, expired, _ := a.CreateAPIKey(admin.ID, "old", []Capability{Manager}, nil, time.Now().Add(-time.Minute))
	if identity, _ := a.bearer(expired, http.MethodGet, "/_polo_/mcp"); identity != nil {
		t.Fatal("an expired key works")
	}
	disabled := true
	a.UpdateUser(viewer.ID, UserChange{Disabled: &disabled})
	if identity, _ := a.bearer(key, http.MethodGet, "/_polo_/mcp"); identity != nil {
		t.Fatal("the key of a disabled user works")
	}
	if err := a.DeleteAPIKey(admin.ID, record.ID); !IsNoKey(err) {
		t.Fatalf("revoking another user's key: %v", err)
	}
	a.DeleteUser(viewer.ID)
	if keys, _ := a.APIKeys(viewer.ID); len(keys) != 0 {
		t.Fatalf("the keys of a deleted user: %v", keys)
	}
}
