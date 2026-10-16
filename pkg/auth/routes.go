package auth

import (
	"context"
	"html/template"
	"net/http"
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
	case "login":
		a.loginPage(w, r, "")
	case "token":
		a.tokenLogin(w, r)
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
		writeJSON(w, http.StatusOK, map[string]interface{}{"message": "Ok", "result": map[string]string{"name": identity.Name, "role": string(identity.Role)}})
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
	identity := a.byToken(strings.TrimSpace(r.PostFormValue("token")))
	if identity == nil {
		w.WriteHeader(http.StatusUnauthorized)
		a.loginPage(w, r, "That token is not valid.")
		return
	}
	if err := a.signIn(w, r, identity.Name, identity.Role); err != nil {
		http.Error(w, "could not sign in", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, a.safeNext(r, r.PostFormValue("next")), http.StatusSeeOther)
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
	value, err := sign(a.secret, &f)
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
	fail := func(status int, reason string) {
		w.WriteHeader(status)
		a.loginPage(w, r, reason)
	}
	cookie, err := r.Cookie(flowCookie)
	var f flow
	if err != nil || verify(a.secret, cookie.Value, &f) != nil || expired(f.Expires) || f.State != r.URL.Query().Get("state") {
		fail(http.StatusBadRequest, "The sign-in expired: try again.")
		return
	}
	a.setCookie(w, r, flowCookie, "", -time.Second)
	if e := r.URL.Query().Get("error"); e != "" {
		fail(http.StatusUnauthorized, "The identity provider refused the sign-in: "+e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	provider, config, err := a.oidcConfig(ctx)
	if err != nil {
		a.log.Errorf("%s", err)
		fail(http.StatusBadGateway, "The identity provider cannot be reached.")
		return
	}
	exchanged, err := config.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		a.log.Warnf("OIDC code exchange: %s", err)
		fail(http.StatusUnauthorized, "The sign-in could not be completed.")
		return
	}
	rawIDToken, _ := exchanged.Extra("id_token").(string)
	idToken, err := provider.Verifier(&oidc.Config{ClientID: config.ClientID}).Verify(ctx, rawIDToken)
	if err != nil || idToken.Nonce != f.Nonce {
		a.log.Warnf("OIDC ID token: %v", err)
		fail(http.StatusUnauthorized, "The sign-in could not be verified.")
		return
	}
	var claims struct {
		Email    string `json:"email"`
		Verified *bool  `json:"email_verified"`
	}
	if err := idToken.Claims(&claims); err != nil || claims.Email == "" || (claims.Verified != nil && !*claims.Verified) {
		fail(http.StatusForbidden, "The identity provider sent no verified e-mail address.")
		return
	}
	o := a.conf.OIDC
	if len(o.Allowed) > 0 && !matches(claims.Email, o.Allowed) {
		a.log.Warnf("Sign-in refused: %s is not allowed", claims.Email)
		fail(http.StatusForbidden, claims.Email+" may not use this Polo.")
		return
	}
	role := Builder
	if len(o.Builders) > 0 && !matches(claims.Email, o.Builders) {
		role = Viewer
	}
	if err := a.signIn(w, r, claims.Email, role); err != nil {
		http.Error(w, "could not sign in", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, f.Next, http.StatusFound)
}

var loginTemplate = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sign in · Polo</title>
<style>
:root { --bg: #f4f5f7; --surface: #fff; --text: #1f2430; --muted: #6b7280; --accent: #5e81ac; --line: #e3e6eb; --danger: #bf616a; }
@media (prefers-color-scheme: dark) { :root { --bg: #16181d; --surface: #20242c; --text: #e5e9f0; --muted: #9aa3b2; --accent: #88c0d0; --line: #2e3440; } }
* { box-sizing: border-box; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: var(--bg); color: var(--text);
  font: 15px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif; padding: 16px; }
main { width: 100%; max-width: 380px; background: var(--surface); border: 1px solid var(--line); border-radius: 12px; padding: 28px; }
h1 { margin: 0 0 4px; font-size: 22px; } p { margin: 0 0 20px; color: var(--muted); }
a.button, button { display: block; width: 100%; text-align: center; padding: 10px 14px; border-radius: 8px; border: 0;
  background: var(--accent); color: #fff; font: inherit; font-weight: 600; text-decoration: none; cursor: pointer; }
form { margin-top: 18px; padding-top: 18px; border-top: 1px solid var(--line); }
form:first-child { border: 0; padding: 0; margin: 0; }
label { display: block; font-size: 13px; color: var(--muted); margin-bottom: 6px; }
input { width: 100%; padding: 9px 11px; border-radius: 8px; border: 1px solid var(--line); background: transparent; color: inherit; font: inherit; margin-bottom: 12px; }
.error { color: var(--danger); margin-bottom: 16px; }
</style></head>
<body><main>
<h1>Polo</h1><p>Sign in to see the sessions.</p>
{{if .Error}}<div class="error">{{.Error}}</div>{{end}}
{{if .OIDC}}<a class="button" href="/_polo_/auth/oidc?next={{.Next}}">Sign in with {{.Provider}}</a>{{end}}
{{if .Tokens}}<form method="post" action="/_polo_/auth/token">
<input type="hidden" name="next" value="{{.Next}}">
<label for="token">Access token</label><input id="token" name="token" type="password" autocomplete="current-password" required>
<button type="submit">Sign in with a token</button></form>{{end}}
</main></body></html>`))

func (a *Authenticator) loginPage(w http.ResponseWriter, r *http.Request, failure string) {
	next := r.URL.Query().Get("next")
	if r.Method == http.MethodPost {
		next = r.PostFormValue("next")
	}
	provider := "your account"
	if a.conf.OIDC != nil && a.conf.OIDC.ProviderName != "" {
		provider = a.conf.OIDC.ProviderName
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	loginTemplate.Execute(w, map[string]interface{}{
		"Error": failure, "Next": a.safeNext(r, next), "OIDC": a.conf.OIDC != nil,
		"Provider": provider, "Tokens": len(a.tokens) > 0,
	})
}
