//go:build !windows

package blackbox

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProvider is an OIDC identity provider signing in whoever is set as next
type fakeProvider struct {
	*httptest.Server
	key      *rsa.PrivateKey
	mutex    sync.Mutex
	next     string // e-mail address of the next sign-in
	requests map[string]url.Values
}

func newFakeProvider(t *testing.T) *fakeProvider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: key, requests: map[string]url.Values{}}
	mux := http.NewServeMux()
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	b64 := base64.RawURLEncoding.EncodeToString
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": b64(key.PublicKey.N.Bytes()), "e": b64(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		code := fmt.Sprintf("code-%d", time.Now().UnixNano())
		p.mutex.Lock()
		p.requests[code] = r.URL.Query()
		p.mutex.Unlock()
		redirect, _ := url.Parse(r.URL.Query().Get("redirect_uri"))
		q := redirect.Query()
		q.Set("code", code)
		q.Set("state", r.URL.Query().Get("state"))
		redirect.RawQuery = q.Encode()
		http.Redirect(w, r, redirect.String(), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		p.mutex.Lock()
		authorize, ok := p.requests[r.PostForm.Get("code")]
		email := p.next
		p.mutex.Unlock()
		// PKCE: the verifier must match the challenge of the authorization request
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || authorize.Get("code_challenge") != b64(sum[:]) {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		header := b64([]byte(`{"alg":"RS256","kid":"k1","typ":"JWT"}`))
		claims, _ := json.Marshal(map[string]interface{}{
			"iss": p.URL, "aud": authorize.Get("client_id"), "sub": email, "email": email, "email_verified": true,
			"nonce": authorize.Get("nonce"), "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		signed := header + "." + b64(claims)
		digest := sha256.Sum256([]byte(signed))
		signature, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "access", "token_type": "Bearer", "expires_in": 3600, "id_token": signed + "." + b64(signature),
		})
	})
	return p
}

// signInWithOIDC goes through the whole redirect dance as a browser would,
// and returns the client (its cookies) and the status of the callback: 302 signed in, or 303 back
// to the sign-in page, whose error tells why (failure)
func signInWithOIDC(t *testing.T, e *env, provider *fakeProvider, email string) (*http.Client, int) {
	client, status, _ := signInWithOIDCFailure(t, e, provider, email)
	return client, status
}

func signInWithOIDCFailure(t *testing.T, e *env, provider *fakeProvider, email string) (*http.Client, int, string) {
	t.Helper()
	provider.mutex.Lock()
	provider.next = email
	provider.mutex.Unlock()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	next := e.polo.URL + "/_polo_/"
	location := e.polo.URL + "/_polo_/auth/oidc?next=" + url.QueryEscape(next)
	for i := 0; i < 5; i++ {
		resp, err := client.Get(location)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusSeeOther {
			back, _ := url.Parse(resp.Header.Get("Location"))
			if back == nil || back.Path != "/_polo_/auth/login" {
				t.Fatalf("a failed sign-in went to %s", resp.Header.Get("Location"))
			}
			return client, resp.StatusCode, back.Query().Get("error")
		}
		if resp.StatusCode != http.StatusFound {
			return client, resp.StatusCode, ""
		}
		location = resp.Header.Get("Location")
		if location == next {
			return client, http.StatusFound, ""
		}
	}
	t.Fatalf("too many redirects, last %s", location)
	return nil, 0, ""
}

func TestAuthWithOIDC(t *testing.T) {
	t.Parallel()
	fixedSince(t, "S1: v1 has no authentication")
	provider := newFakeProvider(t)
	e := startEnv(t, envOptions{
		auth: []string{"Authorization", "Bearer " + builderToken},
		globalExtra: []string{
			"auth:",
			"  cookie_secret: test-cookie-secret-0123456789abcdef",
			"  tokens:",
			"    - name: ci",
			"      token: " + builderToken,
			"  oidc:",
			"    issuer: " + provider.URL,
			"    client_id: polo",
			"    client_secret: secret",
			"    redirect_url: http://127.0.0.1:POLO_PORT/_polo_/auth/callback",
			"    allowed: ['@acme.dev']",
			"    builders: [boss@acme.dev]",
		},
	})

	// A builder of the allowed domain
	client, status := signInWithOIDC(t, e, provider, "boss@acme.dev")
	if status != http.StatusFound {
		t.Fatalf("builder sign-in: %d", status)
	}
	me := struct {
		Result struct{ Name, Role string } `json:"result"`
	}{}
	resp, err := client.Get(e.polo.URL + "/_polo_/auth/me")
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if me.Result.Name != "boss@acme.dev" || me.Result.Role != "builder" {
		t.Fatalf("me = %+v", me)
	}
	if resp, _ := client.Get(e.polo.URL + "/_polo_/api/status"); resp.StatusCode != http.StatusOK {
		t.Fatalf("signed-in API call: %d", resp.StatusCode)
	}

	// Somebody else of the domain is a viewer
	client, _ = signInWithOIDC(t, e, provider, "intern@acme.dev")
	body := strings.NewReader(`{"checkout":"main","applicationName":"app"}`)
	if resp, _ := client.Post(e.polo.URL+"/_polo_/api/session/", "application/json", body); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer creating a session: %d", resp.StatusCode)
	}

	// Outside of the allowed domain: refused
	client, status, failure := signInWithOIDCFailure(t, e, provider, "someone@elsewhere.dev")
	if status != http.StatusSeeOther || failure != "not_allowed" {
		t.Fatalf("outsider sign-in: %d %q", status, failure)
	}
	if resp, _ := client.Get(e.polo.URL + "/_polo_/api/status"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("outsider API call: %d", resp.StatusCode)
	}

	// A forged state does not get through
	resp, err = http.Get(e.polo.URL + "/_polo_/auth/callback?code=x&state=forged")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// Back to the sign-in page (http.Get follows it), which says the sign-in expired
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/_polo_/auth/login" || resp.Request.URL.Query().Get("error") != "expired" {
		t.Fatalf("forged callback: %d %s", resp.StatusCode, resp.Request.URL)
	}
}
