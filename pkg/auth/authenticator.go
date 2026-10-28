package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
	"golang.org/x/oauth2"
)

const (
	// CookieName carries the sign-in (a signed Identity)
	CookieName = "PoloAuth"
	flowCookie = "PoloAuthFlow"
	flowTTL    = 10 * time.Minute
)

type token struct {
	name string
	hash [32]byte
	role Role
}

// Authenticator checks who sends each request
type Authenticator struct {
	enabled bool
	conf    models.AuthConfiguration
	secret  []byte
	ttl     time.Duration
	tokens  []token
	log     logging.Logger
	// sessions looks sessions up for the visitors (see visitors.go)
	sessions SessionLookup

	oidcMutex sync.Mutex
	provider  *oidc.Provider
	oauth     *oauth2.Config
}

// secretValue reads ${ENV_VAR} values from the environment
var secretValue = utils.SecretValue

// New checks the configuration; an error must stop Polo (it must not start open by mistake)
func New(conf models.AuthConfiguration, logger logging.Logger) (*Authenticator, error) {
	a := &Authenticator{enabled: conf.Enabled(), conf: conf, log: logger}
	if !a.enabled {
		return a, nil
	}
	for i, t := range conf.Tokens {
		value := secretValue(t.Token)
		if t.Name == "" || len(value) < 16 {
			return nil, fmt.Errorf("global.auth.tokens[%d]: a name and a token of 16 characters at least are required", i)
		}
		role, ok := ParseRole(t.Role)
		if !ok {
			return nil, fmt.Errorf("global.auth.tokens[%d].role %q: use builder or viewer", i, t.Role)
		}
		a.tokens = append(a.tokens, token{name: t.Name, hash: sha256.Sum256([]byte(value)), role: role})
	}
	if o := conf.OIDC; o != nil {
		if o.Issuer == "" || o.ClientID == "" || o.RedirectURL == "" {
			return nil, errors.New("global.auth.oidc: issuer, client_id and redirect_url are required")
		}
	}
	if secret := secretValue(conf.CookieSecret); secret != "" {
		if len(secret) < 32 {
			return nil, errors.New("global.auth.cookie_secret: 32 characters at least")
		}
		a.secret = []byte(secret)
	} else {
		a.secret = make([]byte, 32)
		rand.Read(a.secret)
		logger.Warnf("global.auth.cookie_secret is not set: signing in again is needed after every restart")
	}
	a.ttl = time.Duration(conf.SessionTTL) * time.Hour
	if a.ttl <= 0 {
		a.ttl = 12 * time.Hour
	}
	return a, nil
}

func (a *Authenticator) Enabled() bool {
	return a.enabled
}

// isPublic are the paths open to everybody: probes, static assets, signed webhooks
func isPublic(path string) bool {
	for _, prefix := range []string{"/_polo_/api/ping", "/_polo_/api/healthz", "/_polo_/api/readyz", "/_polo_/public/", "/_polo_/webhooks/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// everybody is who sends requests when auth is off
var everybody = &Identity{Role: Builder}

// Middleware identifies each request (FromRequest, CanBuild) and asks for a sign-in where needed
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	if !a.enabled {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/_polo_/auth/me" {
				// Nobody signs in: the manager shows no account
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/_polo_/auth/") {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(withIdentity(r.Context(), everybody)))
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/_polo_/auth/login" {
			// The sign-in page: the manager app, which reads /_polo_/auth/methods
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(path, "/_polo_/auth/") {
			a.serveAuth(w, r)
			return
		}
		if isPublic(path) {
			next.ServeHTTP(w, r)
			return
		}
		polo := strings.HasPrefix(path, "/_polo_")
		identity := a.identify(r, polo)
		if !polo {
			// The sign-in cookie is Polo's: the application does not get it
			stripCookie(r, CookieName)
		}
		if identity == nil {
			// The applications: the router knows which one a request goes to, and asks for a
			// sign-in unless it is public (access, or public_sessions; routing/access.go)
			if !polo {
				next.ServeHTTP(w, r)
				return
			}
			if polo && a.visitorMay(r) {
				next.ServeHTTP(w, r)
				return
			}
			a.challenge(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(withIdentity(r.Context(), identity)))
	})
}

// identify reads the sign-in cookie, or (for Polo's own paths: the applications may use
// the header themselves) a bearer token
func (a *Authenticator) identify(r *http.Request, polo bool) *Identity {
	if polo {
		if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
			return a.byToken(strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")))
		}
	}
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return nil
	}
	var identity Identity
	if err := verify(a.secret, cookie.Value, &identity); err != nil || expired(identity.Expires) || identity.Expires == 0 {
		return nil
	}
	return &identity
}

func (a *Authenticator) byToken(value string) *Identity {
	hash := sha256.Sum256([]byte(value))
	var found *Identity
	for _, t := range a.tokens {
		// Every token gets compared: the time taken tells nothing
		if subtle.ConstantTimeCompare(hash[:], t.hash[:]) == 1 {
			found = &Identity{Name: t.name, Role: t.role}
		}
	}
	return found
}

// Challenge sends browsers to the sign-in page, API clients a 401
func (a *Authenticator) Challenge(w http.ResponseWriter, r *http.Request) {
	a.challenge(w, r)
}

func (a *Authenticator) challenge(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, "/_polo_/auth/login?next="+url.QueryEscape(requestURL(r)), http.StatusFound)
		return
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="polo"`)
	writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Sign in required", "reason": "unauthorized"})
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// requestURL is the URL the browser asked for (the scheme from a proxy in front, if any)
func requestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s%s", scheme, r.Host, r.URL.RequestURI())
}

// safeNext keeps redirects after the sign-in on this host, or on the hosts the cookie covers
func (a *Authenticator) safeNext(r *http.Request, next string) string {
	u, err := url.Parse(next)
	if err != nil || next == "" {
		return "/_polo_/"
	}
	if u.Host == "" && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(next, "//") {
		return next
	}
	host := strings.ToLower(u.Hostname())
	requestHost := strings.ToLower(r.Host)
	if h, _, err := splitHost(requestHost); err == nil {
		requestHost = h
	}
	domain := strings.Trim(strings.ToLower(a.conf.CookieDomain), ".")
	if (u.Scheme == "http" || u.Scheme == "https") && (host == requestHost || (domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)))) {
		return next
	}
	return "/_polo_/"
}

func splitHost(host string) (string, string, error) {
	if i := strings.LastIndex(host, ":"); i > 0 && !strings.Contains(host[i:], "]") {
		return host[:i], host[i+1:], nil
	}
	return host, "", nil
}

func (a *Authenticator) secure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (a *Authenticator) setCookie(w http.ResponseWriter, r *http.Request, name string, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Domain:   a.conf.CookieDomain,
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   a.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *Authenticator) signIn(w http.ResponseWriter, r *http.Request, name string, role Role) error {
	value, err := sign(a.secret, &Identity{Name: name, Role: role, Expires: time.Now().Add(a.ttl).Unix()})
	if err != nil {
		return err
	}
	a.setCookie(w, r, CookieName, value, a.ttl)
	a.log.Infof("Signed in: %s (%s)", name, role)
	return nil
}

// stripCookie removes a cookie from the request
func stripCookie(r *http.Request, name string) {
	cookies := r.Cookies()
	if len(cookies) == 0 {
		return
	}
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name != name {
			r.AddCookie(c)
		}
	}
}

func randomString() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// oidcConfig discovers the provider on first use (it may be unreachable when Polo starts)
func (a *Authenticator) oidcConfig(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	a.oidcMutex.Lock()
	defer a.oidcMutex.Unlock()
	if a.provider != nil {
		return a.provider, a.oauth, nil
	}
	o := a.conf.OIDC
	provider, err := oidc.NewProvider(ctx, o.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("OIDC discovery of %s: %w", o.Issuer, err)
	}
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	}
	a.provider = provider
	a.oauth = &oauth2.Config{
		ClientID:     o.ClientID,
		ClientSecret: secretValue(o.ClientSecret),
		RedirectURL:  o.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       scopes,
	}
	return a.provider, a.oauth, nil
}

// matches tells whether an e-mail address is in a list of addresses and @domains
func matches(email string, list []string) bool {
	email = strings.ToLower(email)
	for _, entry := range list {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == email || (strings.HasPrefix(entry, "@") && strings.HasSuffix(email, entry)) {
			return true
		}
	}
	return false
}
