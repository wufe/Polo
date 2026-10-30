package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
)

func newTestAuthenticator(t *testing.T, conf models.AuthConfiguration) *Authenticator {
	t.Helper()
	a, err := New(conf, storage.NewMemoryDB(), logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestSafeNextStaysOnPoloHosts(t *testing.T) {
	a := newTestAuthenticator(t, models.AuthConfiguration{
		Tokens:       []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123"}},
		CookieDomain: "example.com",
	})
	r := httptest.NewRequest(http.MethodGet, "http://polo.example.com/_polo_/auth/login", nil)
	for next, want := range map[string]string{
		"/_polo_/session/x":                     "/_polo_/session/x",
		"https://brave-turing.example.com/page": "https://brave-turing.example.com/page",
		"http://polo.example.com/":              "http://polo.example.com/",
		"https://evil.dev/":                     "/_polo_/",
		"//evil.dev/":                           "/_polo_/",
		"https://example.com.evil.dev/":         "/_polo_/",
		"javascript:alert(1)":                   "/_polo_/",
		"":                                      "/_polo_/",
	} {
		if got := a.safeNext(r, next); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", next, got, want)
		}
	}
}

func TestSignedValuesCannotBeForged(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	value, err := sign(secret, &Identity{Name: "intern@acme.dev", Role: Viewer, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	var identity Identity
	if err := verify(secret, value, &identity); err != nil || identity.Role != Viewer {
		t.Fatalf("verify: %v %+v", err, identity)
	}
	// Promoting oneself breaks the signature
	payload, signature, _ := strings.Cut(value, ".")
	decoded, _ := base64.RawURLEncoding.DecodeString(payload)
	promoted := strings.Replace(string(decoded), `"r":"viewer"`, `"r":"builder"`, 1)
	if promoted == string(decoded) {
		t.Fatalf("payload %s", decoded)
	}
	forged := base64.RawURLEncoding.EncodeToString([]byte(promoted)) + "." + signature
	if verify(secret, forged, &identity) == nil {
		t.Fatal("a tampered payload passed")
	}
	if verify([]byte("another secret, of 32 characters!"), value, &identity) == nil {
		t.Fatal("another secret accepted the value")
	}
}

func TestTokensAndSecretsFromTheEnvironment(t *testing.T) {
	t.Setenv("POLO_TEST_TOKEN", "token-from-the-environment")
	a := newTestAuthenticator(t, models.AuthConfiguration{
		Tokens: []models.AuthToken{{Name: "ci", Token: "${POLO_TEST_TOKEN}", Role: "viewer"}},
	})
	if identity := a.byToken("token-from-the-environment"); identity == nil || identity.Name != "ci" || identity.Role != Viewer {
		t.Fatalf("byToken = %+v", identity)
	}
	if a.byToken("${POLO_TEST_TOKEN}") != nil {
		t.Fatal("the reference itself works as a token")
	}
}

func TestBrokenConfigurationsAreRefused(t *testing.T) {
	for name, conf := range map[string]models.AuthConfiguration{
		"short token":   {Tokens: []models.AuthToken{{Name: "ci", Token: "short"}}},
		"unknown role":  {Tokens: []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123", Role: "superuser"}}},
		"short secret":  {Tokens: []models.AuthToken{{Name: "ci", Token: "0123456789abcdef0123"}}, CookieSecret: "short"},
		"oidc, no id":   {OIDC: &models.OIDCConfiguration{Issuer: "https://id.example.com", RedirectURL: "https://p/cb"}},
		"missing token": {Tokens: []models.AuthToken{{Name: "ci", Token: "${POLO_UNSET_VARIABLE}"}}},
	} {
		if _, err := New(conf, storage.NewMemoryDB(), logging.Discard()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestWithoutConfigurationEverybodyBuilds(t *testing.T) {
	a := newTestAuthenticator(t, models.AuthConfiguration{})
	var canBuild bool
	a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		canBuild = Can(r, "app", "main", Build)
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/_polo_/api/status", nil))
	if !canBuild {
		t.Fatal("auth off, and yet not a builder")
	}
}

func TestMatches(t *testing.T) {
	list := []string{"@acme.dev", "Boss@Other.dev"}
	for email, want := range map[string]bool{"a@acme.dev": true, "boss@other.dev": true, "a@acme.dev.evil": false, "x@notacme.dev": false} {
		if got := matches(email, list); got != want {
			t.Errorf("matches(%q) = %v", email, got)
		}
	}
}
