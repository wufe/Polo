package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"golang.org/x/oauth2"
)

const (
	// CookieName carries the sign-in (a signed Identity)
	CookieName = "PoloAuth"
	flowCookie = "PoloAuthFlow"
	flowTTL    = 10 * time.Minute

	// The keys of polo.db the cookies are signed with (see cookieKey)
	cookieBaseKey  = "cookie"
	cookieEpochKey = "cookie_epoch"
)

type token struct {
	name string
	hash [32]byte
	role Role
}

// Authenticator checks who sends each request
type Authenticator struct {
	conf   models.AuthConfiguration
	ttl    time.Duration
	tokens []token
	log    logging.Logger
	// sessions looks sessions up for the visitors (see visitors.go)
	sessions SessionLookup

	database storage.Database
	users    *Users
	setup    setupCode
	limits   *limiter
	signIns  *signIns
	// clientAddress reads who sends a request (see limits.go)
	clientAddress func(r *http.Request) string
	// configured are the users of the configuration (global.auth.users), file the configuration
	// file that has them (see configured.go)
	configured []configuredUser
	file       string
	// adminMutex keeps the last admin (see admin.go)
	adminMutex sync.Mutex
	// applications finds the configuration of an application, applicationNames lists them (see
	// capabilities.go)
	applications     ApplicationLookup
	applicationNames func() []string
	// roles is global.auth.roles: the admin page changes it while Polo runs
	rolesMutex sync.RWMutex
	roles      models.Roles
	// public is publicKey of polo.db (see setup.go)
	public atomic.Bool

	// base and master sign the cookies (see cookieKey)
	keyMutex sync.RWMutex
	base     []byte
	master   []byte

	oidcMutex sync.Mutex
	provider  *oidc.Provider
	oauth     *oauth2.Config
}

// secretValue reads ${ENV_VAR} values from the environment
var secretValue = utils.SecretValue

// CheckConfiguration tells what is wrong with global.auth: what stops Polo at its start (the
// administration checks a change before writing it)
func CheckConfiguration(conf models.AuthConfiguration) error {
	for i, t := range conf.Tokens {
		if t.Name == "" || len(secretValue(t.Token)) < 16 {
			return fmt.Errorf("global.auth.tokens[%d]: a name and a token of 16 characters at least are required", i)
		}
		if _, ok := ParseRole(t.Role); !ok {
			return fmt.Errorf("global.auth.tokens[%d].role %q: use admin, builder or viewer", i, t.Role)
		}
	}
	seen := map[string]bool{}
	for i, u := range conf.Users {
		if CheckNameRules(u.Name) != nil {
			return fmt.Errorf("global.auth.users[%d]: %s", i, ErrNameRules)
		}
		if seen[strings.ToLower(u.Name)] {
			return fmt.Errorf("global.auth.users[%d]: %s is there twice", i, u.Name)
		}
		seen[strings.ToLower(u.Name)] = true
		if _, err := ParsePasswordHash(secretValue(u.PasswordHash)); err != nil {
			return fmt.Errorf("global.auth.users[%d].password_hash: %s; polo hash-password makes one", i, err)
		}
		if _, ok := ParseRole(u.Role); !ok {
			return fmt.Errorf("global.auth.users[%d].role %q: use admin, builder or viewer", i, u.Role)
		}
	}
	if err := models.ValidateRoles(conf.Roles, "global.auth"); err != nil {
		return err
	}
	if o := conf.OIDC; o != nil && (o.Issuer == "" || o.ClientID == "" || o.RedirectURL == "") {
		return errors.New("global.auth.oidc: issuer, client_id and redirect_url are required")
	}
	if secret := secretValue(conf.CookieSecret); secret != "" && len(secret) < 32 {
		return errors.New("global.auth.cookie_secret: 32 characters at least")
	}
	return nil
}

// New checks the configuration, and reads the users and the keys of the database; an error
// must stop Polo (it must not start open by mistake)
func New(conf models.AuthConfiguration, database storage.Database, logger logging.Logger) (*Authenticator, error) {
	if err := CheckConfiguration(conf); err != nil {
		return nil, err
	}
	a := &Authenticator{conf: conf, log: logger, database: database, users: NewUsers(database), limits: newLimiter(), signIns: newSignIns(database)}
	for _, t := range conf.Tokens {
		role, _ := ParseRole(t.Role)
		a.tokens = append(a.tokens, token{name: t.Name, hash: sha256.Sum256([]byte(secretValue(t.Token))), role: role})
	}
	a.readConfiguredUsers(conf.Users)
	a.roles = conf.Roles
	if _, set := conf.Roles[string(Anonymous)]; !set && (conf.PublicSessions || conf.PublicHelper) {
		logger.Warnf("global.auth.public_sessions and public_helper are still read: global.auth.roles.anonymous says it now (%s)", grantsNames(a.legacyPublic()))
	}
	// The cookies are signed with cookie_secret when set, else with a key made once and kept
	// in polo.db: a restart signs nobody out
	if secret := secretValue(conf.CookieSecret); secret != "" {
		a.base = []byte(secret)
	} else {
		random := make([]byte, 32)
		rand.Read(random)
		kept, err := database.EnsureKey(cookieBaseKey, random)
		if err != nil {
			return nil, fmt.Errorf("the key of the sign-in cookies: %w", err)
		}
		a.base = kept
	}
	epoch, err := database.LoadKey(cookieEpochKey)
	if err != nil {
		return nil, fmt.Errorf("the key of the sign-in cookies: %w", err)
	}
	a.master = masterKey(a.base, epoch)
	if public, err := database.LoadKey(publicKey); err == nil && string(public) == "true" {
		a.public.Store(true)
	}
	a.ttl = time.Duration(conf.SessionTTL) * time.Hour
	if a.ttl <= 0 {
		a.ttl = 12 * time.Hour
	}
	// The sign-ins of credentials changed or gone while Polo did not run
	a.PruneSignIns()
	return a, nil
}

// Enabled tells whether Polo asks for a sign-in: with tokens, OIDC or a user. It changes while
// Polo runs: the first admin turns it on
func (a *Authenticator) Enabled() bool {
	return len(a.tokens) > 0 || len(a.configured) > 0 || a.conf.OIDC != nil || a.users.Count() > 0
}

// PublicByDefault tells whether the applications without an access of their own are open to
// visitors because of the setup (public_sessions says it in the configuration)
func (a *Authenticator) PublicByDefault() bool {
	return a.public.Load()
}

// Users are the users of polo.db
func (a *Authenticator) Users() *Users {
	return a.users
}

// masterKey is what signs the cookies, with the stamp of each credential: a new epoch signs
// everybody out
func masterKey(base []byte, epoch []byte) []byte {
	mac := hmac.New(sha256.New, base)
	mac.Write(epoch)
	return mac.Sum(nil)
}

// cookieKey signs the cookies of a credential: made of the master key and of its stamp, which
// changes when they have to sign in again (a new password)
func (a *Authenticator) cookieKey(who string, stamp string) []byte {
	a.keyMutex.RLock()
	master := a.master
	a.keyMutex.RUnlock()
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(who + "\x00" + stamp))
	return mac.Sum(nil)
}

// SignOutEverybody changes the master key: every cookie signed so far is refused
func (a *Authenticator) SignOutEverybody() error {
	epoch := make([]byte, 32)
	rand.Read(epoch)
	if err := a.database.SaveKey(cookieEpochKey, epoch); err != nil {
		return err
	}
	a.keyMutex.Lock()
	a.master = masterKey(a.base, epoch)
	a.keyMutex.Unlock()
	a.signIns.clear()
	a.log.Infof("Everybody signed out")
	return nil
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// What the handlers ask (Can) is decided here
		r = r.WithContext(withPolicy(r.Context(), a))
		if !a.Enabled() {
			a.serveOpen(w, r, next)
			return
		}
		if path == "/_polo_/auth/login" || (path == SetupPage && r.Method == http.MethodGet) {
			// The sign-in page and the setup: the manager app, which reads /_polo_/auth/methods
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
		if identity.Scopes != nil && !keyMay(r, identity) {
			writeJSON(w, http.StatusForbidden, map[string]string{"message": "Forbidden", "reason": "This API key may not do that (its capabilities)"})
			return
		}
		next.ServeHTTP(w, r.WithContext(withIdentity(r.Context(), identity)))
	})
}

// serveOpen answers while nobody has to sign in: everybody is a builder, as Polo always was.
// Of the sign-in routes there are the setup of the first admin and what its page reads
func (a *Authenticator) serveOpen(w http.ResponseWriter, r *http.Request, next http.Handler) {
	path := r.URL.Path
	switch {
	case path == "/_polo_/auth/me":
		// Nobody signs in: the manager shows no account
		w.WriteHeader(http.StatusNoContent)
	case path == SetupPage && r.Method == http.MethodGet:
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	case path == SetupPage, path == "/_polo_/auth/methods":
		a.serveAuth(w, r)
	case strings.HasPrefix(path, "/_polo_/auth/"):
		http.NotFound(w, r)
	default:
		next.ServeHTTP(w, r.WithContext(withIdentity(r.Context(), everybody)))
	}
}

// identify reads the sign-in cookie, or (for Polo's own paths: the applications may use
// the header themselves) a bearer token
func (a *Authenticator) identify(r *http.Request, polo bool) *Identity {
	if polo {
		if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
			value := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
			if identity := a.byToken(value); identity != nil {
				return identity
			}
			// An API key of a user (keys.go)
			return a.byAPIKey(value)
		}
	}
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return nil
	}
	return a.fromCookie(cookie.Value)
}

// ticket is what the sign-in cookie says: who signed in (a credential: see credential), when,
// until when
type ticket struct {
	Who     string `json:"u"`
	Issued  int64  `json:"i"`
	Expires int64  `json:"e"`
	// SignIn is the browser's sign-in (signins.go); a cookie made before Polo kept them has none
	SignIn string `json:"s,omitempty"`
}

// fromCookie is who a sign-in cookie names, when it is still theirs: signed with the key of
// their credential as it is now, not expired; their role is the one they have now
func (a *Authenticator) fromCookie(value string) *Identity {
	var claimed ticket
	if peek(value, &claimed) != nil || claimed.Expires == 0 || expired(claimed.Expires) {
		return nil
	}
	identity, stamp := a.credential(claimed.Who)
	if identity == nil {
		return nil
	}
	var t ticket
	if verify(a.cookieKey(claimed.Who, stamp), value, &t) != nil || t.Who != claimed.Who {
		return nil
	}
	if t.SignIn != "" && !a.signIns.seen(t.SignIn, t.Who, stamp, time.Now()) {
		return nil
	}
	identity.Expires, identity.SignIn = t.Expires, t.SignIn
	return identity
}

// credential finds who signed in as Polo knows them now, with the stamp of their cookies; nil
// when it knows them no more. Who is u:<id> (a user of polo.db, stamped with their stamp),
// t:<a hash of the token> (a token: a changed one is another credential) or o:<e-mail> (OIDC,
// as allowed and builders say now)
func (a *Authenticator) credential(who string) (*Identity, string) {
	kind, name, _ := strings.Cut(who, ":")
	switch kind {
	case "u":
		user, ok := a.users.ByID(name)
		if !ok || user.Disabled {
			return nil, ""
		}
		if role, ok := ParseRole(user.Role); ok {
			return &Identity{Who: who, Name: user.Name, Role: role}, user.Stamp
		}
	case "t":
		for _, t := range a.tokens {
			if tokenRef(t) == who {
				return &Identity{Who: who, Name: t.name, Role: t.role}, ""
			}
		}
	case "y":
		if user, ok := a.configuredUser(name); ok {
			return &Identity{Who: who, Name: user.name, Role: user.role}, user.stamp()
		}
	case "o":
		if role, ok := a.oidcRole(name); ok {
			return &Identity{Who: who, Name: name, Role: role}, ""
		}
	}
	return nil, ""
}

// userRef and tokenRef are what the cookies call a user and a token (see credential)
func userRef(user storage.UserRecord) string {
	return "u:" + user.ID
}

func tokenRef(t token) string {
	sum := sha256.Sum256(t.hash[:])
	return "t:" + hex.EncodeToString(sum[:12])
}

func (a *Authenticator) byToken(value string) *Identity {
	hash := sha256.Sum256([]byte(value))
	var found *Identity
	for _, t := range a.tokens {
		// Every token gets compared: the time taken tells nothing
		if subtle.ConstantTimeCompare(hash[:], t.hash[:]) == 1 {
			found = &Identity{Who: tokenRef(t), Name: t.name, Role: t.role}
		}
	}
	return found
}

// byPassword is the user with that name and password, with their stamp; nil (after as long as
// a password checked) when there is none. A user of polo.db wins over one of the configuration
func (a *Authenticator) byPassword(name string, password string) (*Identity, string) {
	user, ok := a.users.ByName(name)
	if !ok {
		if configured, ok := a.configuredUser(name); ok {
			if !checkPassword(configured.hash, password) {
				return nil, ""
			}
			return &Identity{Who: configured.ref(), Name: configured.name, Role: configured.role}, configured.stamp()
		}
	}
	if !ok || user.PasswordHash == "" {
		dummyCheck(password)
		return nil, ""
	}
	if !checkPassword(user.PasswordHash, password) || user.Disabled {
		return nil, ""
	}
	role, ok := ParseRole(user.Role)
	if !ok {
		return nil, ""
	}
	if needsRehash(user.PasswordHash) {
		a.users.rehash(user.ID, password)
	}
	return &Identity{Who: userRef(user), Name: user.Name, Role: role}, user.Stamp
}

// oidcRole is the role of somebody the identity provider signed in: none when they may not
// sign in (allowed), a viewer when they are not among the builders
func (a *Authenticator) oidcRole(email string) (Role, bool) {
	o := a.conf.OIDC
	if o == nil || email == "" || (len(o.Allowed) > 0 && !matches(email, o.Allowed)) {
		return "", false
	}
	if len(o.Builders) > 0 && !matches(email, o.Builders) {
		return Viewer, true
	}
	return Builder, true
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

// signIn gives the browser the cookie of a credential, signed with its stamp
func (a *Authenticator) signIn(w http.ResponseWriter, r *http.Request, identity *Identity, stamp string) error {
	value, err := a.newSignIn(r, identity, stamp)
	if err != nil {
		return err
	}
	a.setCookie(w, r, CookieName, value, a.ttl)
	a.log.Infof("Signed in: %s (%s)", identity.Name, identity.Role)
	return nil
}

// ticket is the value of the cookie of a credential, signed with its stamp, naming its sign-in
func (a *Authenticator) ticket(identity *Identity, stamp string, signIn string) (string, error) {
	now := time.Now()
	return sign(a.cookieKey(identity.Who, stamp), &ticket{Who: identity.Who, Issued: now.Unix(), Expires: now.Add(a.ttl).Unix(), SignIn: signIn})
}

// flowKey signs the cookie of an OIDC sign-in under way
func (a *Authenticator) flowKey() []byte {
	return a.cookieKey("flow", "")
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
