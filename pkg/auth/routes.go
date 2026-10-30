package auth

import (
	"context"
	"github.com/wufe/polo/pkg/storage"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// flow is what the OIDC redirect must find again when it comes back
type flow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"x"`
	Expires  int64  `json:"e"`
}

func (a *Authenticator) serveAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch strings.TrimPrefix(r.URL.Path, "/_polo_/auth/") {
	case "methods":
		// What the sign-in page offers
		provider := ""
		if a.conf.OIDC != nil {
			provider = a.conf.OIDC.ProviderName
			if provider == "" {
				provider = "your account"
			}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"message": "Ok", "result": map[string]interface{}{
			"tokens": len(a.tokens) > 0, "oidc": a.conf.OIDC != nil, "provider": provider,
			"password": a.users.Count() > 0 || len(a.configured) > 0, "setup": a.setupActive(),
		}})
	case "token":
		a.tokenLogin(w, r)
	case "password":
		a.passwordLogin(w, r)
	case "setup":
		a.setupAdmin(w, r)
	case "oidc":
		a.oidcStart(w, r)
	case "callback":
		a.oidcCallback(w, r)
	case "logout":
		a.setCookie(w, r, CookieName, "", -time.Second)
		http.Redirect(w, r, "/_polo_/auth/login", http.StatusFound)
	case "me":
		identity := a.identify(r, true)
		if identity == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Sign in required", "reason": "unauthorized"})
			return
		}
		// kind: user (of polo.db: may change their password here), configured, token or oidc
		// capabilities: what they may do with each application (as a whole: a branch rule may say
		// otherwise, the server decides)
		writeJSON(w, http.StatusOK, map[string]interface{}{"message": "Ok", "result": map[string]interface{}{
			"name": identity.Name, "role": string(identity.Role), "kind": identity.Kind(), "capabilities": a.Capabilities(identity),
		}})
	default:
		http.NotFound(w, r)
	}
}

func (a *Authenticator) tokenLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	// The sign-in page asks for JSON; a plain form gets redirects
	page := strings.Contains(r.Header.Get("Accept"), "application/json")
	next := a.safeNext(r, r.PostFormValue("next"))
	address := a.address(r)
	if wait := a.limits.wait(address, "token"); wait > 0 {
		a.limited(w, r, wait, next, page)
		return
	}
	identity := a.byToken(strings.TrimSpace(r.PostFormValue("token")))
	if identity == nil {
		a.limits.failed(address, "token")
		if page {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Sign in required", "reason": "invalid_token"})
		} else {
			http.Redirect(w, r, signInURL(next, "token"), http.StatusSeeOther)
		}
		return
	}
	a.limits.succeeded(address, "token")
	a.finishSignIn(w, r, identity, "", next, page)
}

// passwordLogin is POST /_polo_/auth/password (name, password, next): as tokenLogin
func (a *Authenticator) passwordLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	page := strings.Contains(r.Header.Get("Accept"), "application/json")
	next := a.safeNext(r, r.PostFormValue("next"))
	address, name := a.address(r), strings.TrimSpace(r.PostFormValue("name"))
	if wait := a.limits.wait(address, name); wait > 0 {
		a.limited(w, r, wait, next, page)
		return
	}
	identity, stamp := a.byPassword(name, r.PostFormValue("password"))
	if identity == nil {
		a.limits.failed(address, name)
		if page {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Sign in required", "reason": "invalid_password"})
		} else {
			http.Redirect(w, r, signInURL(next, "password"), http.StatusSeeOther)
		}
		return
	}
	a.limits.succeeded(address, name)
	// A temporary password (an admin's) only leads to a password of their own
	if user, ok := a.users.ByID(strings.TrimPrefix(identity.Who, "u:")); ok && strings.HasPrefix(identity.Who, "u:") && user.TemporaryPassword {
		if stamp = a.replaceTemporary(w, r, user, next, page); stamp == "" {
			return
		}
	}
	a.finishSignIn(w, r, identity, stamp, next, page)
}

// replaceTemporary sets the password a user chose (new_password) instead of their temporary one:
// the stamp of their cookie, "" when it answered (none chosen yet, or one the rules refuse)
func (a *Authenticator) replaceTemporary(w http.ResponseWriter, r *http.Request, user storage.UserRecord, next string, page bool) string {
	refuse := func(status int, reason string) string {
		if page {
			writeJSON(w, status, map[string]string{"message": "Sign in required", "reason": reason})
		} else {
			http.Redirect(w, r, signInURL(next, reason), http.StatusSeeOther)
		}
		return ""
	}
	password := r.PostFormValue("new_password")
	switch {
	case password == "":
		return refuse(http.StatusConflict, "password_change")
	case CheckPasswordRules(password) != nil:
		return refuse(http.StatusBadRequest, "weak_password")
	case checkPassword(user.PasswordHash, password):
		return refuse(http.StatusBadRequest, "same_password")
	}
	updated, err := a.users.SetPassword(user.ID, password)
	if err != nil {
		http.Error(w, "could not set the password", http.StatusInternalServerError)
		return ""
	}
	a.log.Infof("User %s chose their password", describe(updated))
	return updated.Stamp
}

// finishSignIn signs a credential in, and sends the browser on (JSON for the sign-in page)
func (a *Authenticator) finishSignIn(w http.ResponseWriter, r *http.Request, identity *Identity, stamp string, next string, page bool) {
	if err := a.signIn(w, r, identity, stamp); err != nil {
		http.Error(w, "could not sign in", http.StatusInternalServerError)
		return
	}
	if page {
		writeJSON(w, http.StatusOK, map[string]interface{}{"message": "Ok", "result": map[string]string{"next": next}})
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (a *Authenticator) oidcStart(w http.ResponseWriter, r *http.Request) {
	if a.conf.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	_, config, err := a.oidcConfig(ctx)
	if err != nil {
		a.log.Errorf("%s", err)
		http.Error(w, "The identity provider cannot be reached", http.StatusBadGateway)
		return
	}
	f := flow{State: randomString(), Nonce: randomString(), Verifier: oauth2.GenerateVerifier(),
		Next: a.safeNext(r, r.URL.Query().Get("next")), Expires: time.Now().Add(flowTTL).Unix()}
	value, err := sign(a.flowKey(), &f)
	if err != nil {
		http.Error(w, "could not sign in", http.StatusInternalServerError)
		return
	}
	a.setCookie(w, r, flowCookie, value, flowTTL)
	http.Redirect(w, r, config.AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)), http.StatusFound)
}

func (a *Authenticator) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if a.conf.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	// A failure goes back to the sign-in page, which tells what happened
	next := "/_polo_/"
	fail := func(failure string, detail string) {
		target := signInURL(next, failure)
		if detail != "" {
			target += "&detail=" + url.QueryEscape(detail)
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	}
	cookie, err := r.Cookie(flowCookie)
	var f flow
	if err != nil || verify(a.flowKey(), cookie.Value, &f) != nil || expired(f.Expires) || f.State != r.URL.Query().Get("state") {
		fail("expired", "")
		return
	}
	next = f.Next
	a.setCookie(w, r, flowCookie, "", -time.Second)
	if e := r.URL.Query().Get("error"); e != "" {
		if !providerError.MatchString(e) {
			e = ""
		}
		fail("refused", e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	provider, config, err := a.oidcConfig(ctx)
	if err != nil {
		a.log.Errorf("%s", err)
		fail("unreachable", "")
		return
	}
	exchanged, err := config.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		a.log.Warnf("OIDC code exchange: %s", err)
		fail("incomplete", "")
		return
	}
	rawIDToken, _ := exchanged.Extra("id_token").(string)
	idToken, err := provider.Verifier(&oidc.Config{ClientID: config.ClientID}).Verify(ctx, rawIDToken)
	if err != nil || idToken.Nonce != f.Nonce {
		a.log.Warnf("OIDC ID token: %v", err)
		fail("unverified", "")
		return
	}
	var claims struct {
		Email    string `json:"email"`
		Verified *bool  `json:"email_verified"`
	}
	if err := idToken.Claims(&claims); err != nil || claims.Email == "" || (claims.Verified != nil && !*claims.Verified) {
		fail("no_email", "")
		return
	}
	role, allowed := a.oidcRole(claims.Email)
	if !allowed {
		a.log.Warnf("Sign-in refused: %s is not allowed", claims.Email)
		fail("not_allowed", "")
		return
	}
	if err := a.signIn(w, r, &Identity{Who: "o:" + claims.Email, Name: claims.Email, Role: role}, ""); err != nil {
		http.Error(w, "could not sign in", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, f.Next, http.StatusFound)
}

// signInURL is the sign-in page (the manager app), with what failed (a code the page explains:
// never text from the URL, which anybody could write)
func signInURL(next string, failure string) string {
	query := url.Values{"next": {next}}
	if failure != "" {
		query.Set("error", failure)
	}
	return "/_polo_/auth/login?" + query.Encode()
}

// providerError is how an OAuth error code looks (access_denied): only those reach the page
var providerError = regexp.MustCompile(`^[a-z_]{1,40}$`)
