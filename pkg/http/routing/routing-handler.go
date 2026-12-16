package routing

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/http/proxy"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/models/output"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

type Handler struct {
	isDev bool
	// domain of the session subdomains (empty when off)
	domain string
	// trusted are the proxies whose X-Forwarded-* headers reach the sessions
	trusted []netip.Prefix
	// auth decides what the roles may (access.go); nil: everybody everything
	auth               *auth.Authenticator
	proxy              *proxy.Handler
	sessionStorage     *storage.Session
	applicationStorage *storage.Application
	query              *services.QueryService
	request            *services.RequestService
	static             *services.StaticService
	logger             logging.Logger
}

// NewHandler creates new routing handler
func NewHandler(environment utils.Environment, global *models.GlobalConfiguration, proxy *proxy.Handler, sessionStorage *storage.Session, applicationStorage *storage.Application, query *services.QueryService, request *services.RequestService, static *services.StaticService, logger logging.Logger) *Handler {
	return &Handler{
		domain:             global.SessionsDomain(),
		trusted:            trustedProxies(global.TrustedProxies, logger),
		isDev:              environment.IsDev(),
		proxy:              proxy,
		sessionStorage:     sessionStorage,
		applicationStorage: applicationStorage,
		query:              query,
		request:            request,
		static:             static,
		logger:             logger,
	}
}

// RouteReverseProxyRequests handles the routing to the right backend service.
// Each service is backed by a session, so we try to find the corresponding session.
//
// In dev mode this function checks if the request path is part of the frontend
// and serves the request proxying it to the Vite dev server.
//
// The session retrieval depends on the session tracking cookie value
// stored in the request object.
// If the session UUID stored in the cookie is valid, this router
// serves the backend service.
//
// If a request URL has a special "smart url" pattern
// (i.e. /s/<checkout>/<path>)
// the request is considered to be a redirect to a specific session
// identified by its checkout, in a specific path.
// The session tracking cookie value is thus skipped.
//
// Smart urls detection takes precedence over evaluation
// of session tracking cookie value.
func (h *Handler) RouteReverseProxyRequests() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An application that lists the host in default_hosts serves it, subdomain or not
		owner := h.hostApplication(r)
		if h.isDev && strings.HasPrefix(r.URL.Path, "/_polo_") {
			h.proxy.ServeDevServer(w, r)
		} else if label, ok := subdomainLabel(r.Host, h.domain); ok && owner == "" && !strings.HasPrefix(r.URL.Path, "/_polo_") {
			// FEATURE: Subdomains: the host names the session
			h.serveSubdomain(w, r, label)
		} else {
			usingSmartURL := false

			var builder proxy.Builder

			// Here the smart url detection is performed
			match := h.tryGetSessionByRequestURL(r)
			session, path, redirect := match.session, match.path, match.redirect
			if match.denied {
				// Nothing runs there, and the sender may not start it: a visitor of an application
				// they may not use signs in first
				if auth.FromRequest(r) == nil && !auth.Can(r, match.application, match.checkout, auth.Use) {
					h.signIn(w, r)
				} else {
					forbidden(w)
				}
				return
			}
			if session != nil {
				usingSmartURL = true
			}
			if session == nil {
				// If smart url detection does not returns a session
				// we use session tracking cookie value to find
				// an existing session with that UUID
				session = h.detectSession(r)
			}
			if !strings.HasPrefix(r.URL.Path, "/_polo_") && (session == nil || !session.IsAlive()) {
				// FEATURE: Main branch serve
				// Retrieves default session
				session = h.getMainSession(owner)
			}
			// Only who may use the application (its roles)
			if session != nil && !mayOnSession(r, session, auth.Use) {
				h.refuse(w, r)
				return
			}

			if session == nil {
				UntrackSession(w)
				h.serveNowhere(w, r, owner)
			} else {
				builder = h.buildSessionEnhancerProxy(session)

				switch session.Status {
				case models.SessionStatusStarted:
					session.MarkAsBeingRequested()
					if usingSmartURL && redirect {
						TrackSession(w, session)
						// Redirects to the root, appending the path
						// got from the "smart url" pattern
						temporaryRedirect(w, fmt.Sprintf("/%s", path))
					} else {
						forward, err := h.findForwardRules(r, session)
						if err != nil {
							h.logger.Errorf("Cannot proxy to session %s: %s", session.UUID, err.Error())
							http.Error(w, "Bad gateway: the session target is not a valid URL", http.StatusBadGateway)
						} else {
							h.serveRev(forward, builder)(w, r)
						}
					}
				case models.SessionStatusStarting, models.SessionStatusDegraded:
					// Not a browser (git, the page's own requests) on the application's own URLs:
					// the build page means nothing to it, it gets a 503 to try again in a moment.
					// The links of Polo (smart URLs, permalinks) still lead to the build page
					if !usingSmartURL && !wantsPage(r) {
						serveWaiting(w, r)
						return
					}
					// Redirects to the session building page
					// appending the path given by the "smart url" pattern.
					// If the request was not generated by a smart url
					// the path will be empty string.
					if usingSmartURL && !redirect {
						// If is a forward link, prepend the "/f/" prefix before the path
						temporaryRedirect(w, fmt.Sprintf("/_polo_/session/%s/f/%s%s", session.UUID, session.Checkout, path))
					} else {
						temporaryRedirect(w, fmt.Sprintf("/_polo_/session/%s/%s", session.UUID, path))
					}
				default:
					UntrackSession(w)
					temporaryRedirect(w, "/_polo_/")
				}
				// The session used to be persisted here, on every proxied request,
				// although a request changes none of the persisted fields
			}
		}
	})
}

func (h *Handler) serveRev(forward ForwardRules, builder proxy.Builder) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		setForwardedHeaders(r, h.trusted)
		w, r = forward(w, r)
		proxy := builder(getHostURL(r.URL))
		h.proxy.Serve(proxy)(w, r)
	}
}

func (h *Handler) detectSession(req *http.Request) *models.Session {
	cookie, err := req.Cookie("PoloSession")
	if err == http.ErrNoCookie {
		return nil
	}
	sessionUUID := cookie.Value
	session := h.sessionStorage.GetByUUID(sessionUUID)
	if session != nil {
		// FEATURE: Hot swap
		// If the found tracked session links to a replacement session
		// use that replacement UUID to look for the updated session.
		replacement := session.GetReplacedBy()
		// If it has been replaced
		if replacement != nil {
			// Search instead for the replacement
			session = h.sessionStorage.GetByUUID(replacement.UUID)
		}
	}
	return session
}

// hostApplication returns the name of the application that lists the host of the request
// in default_hosts (the first one), "" when none does
func (h *Handler) hostApplication(r *http.Request) string {
	for _, application := range h.applicationStorage.GetAll() {
		if conf := application.GetConfiguration(); conf.IsDefaultOn(r.Host) {
			return conf.Name
		}
	}
	return ""
}

// isMainApplication tells whether conf is the application whose main branch serves the
// requests no session claims: the one that owns the host (see hostApplication), or else the
// default one. Never the default one on a host another application owns.
func isMainApplication(conf models.ApplicationConfiguration, owner string) bool {
	if owner != "" {
		return conf.Name == owner
	}
	return conf.IsDefault
}

// getMainSession retrieves a session of the main application (see isMainApplication)
// which is marked as "main"
// Used for retrieving a default session if no session is being tracked
func (h *Handler) getMainSession(owner string) *models.Session {
	sessions := h.sessionStorage.GetAllAliveSessions()
	// A held session (recycle.replace: confirm) only when nothing else serves the branch
	var held *models.Session
	for _, s := range sessions {
		conf := s.GetConfiguration()
		// Its application is the one of the host, or the default one
		if isMainApplication(conf, owner) {
			s.RLock()
			checkout := s.Checkout
			s.RUnlock()
			// Its branch is marked as "main"
			if conf.Branches.BranchIsMain(checkout, h.logger) {
				if s.IsHeld() {
					if held == nil {
						held = s
					}
					continue
				}
				return s
			}
		}
	}
	return held
}

// serveNowhere answers a request no session serves: it goes to the manager. Visitors who did
// not sign in (global.auth) cannot open it: they get the failure page of the main session when
// it failed to start (they may read it, see auth/visitors.go), otherwise a page that waits for
// the application, never the sign-in (TD-001); unless the main application is not public
// (access): then the sign-in
func (h *Handler) serveNowhere(w http.ResponseWriter, r *http.Request, owner string) {
	if auth.FromRequest(r) == nil {
		if !h.mainMay(r, owner, auth.Use) {
			h.signIn(w, r)
			return
		}
		if failed := h.failedMainSession(owner); failed != nil {
			temporaryRedirect(w, "/_polo_/session/failing/"+failed.UUID)
			return
		}
		serveWaiting(w, r)
		return
	}
	temporaryRedirect(w, "/_polo_/")
}

// wantsPage tells whether a request is a browser's asking for a page (not git, nor a page's own
// fetch): it may be sent to a build page
func wantsPage(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// waitingRetry is how often the waiting page reloads itself, in seconds
const waitingRetry = 5

// waitingPage says nothing of Polo: a visitor is waiting for the application
const waitingPage = `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="%d"><title>Starting</title>
<style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;
font:16px/1.5 system-ui,sans-serif;background:Canvas;color:CanvasText}main{text-align:center;padding:24px}
p{opacity:.7;margin:.25em 0 0}</style></head>
<body><main><h1>Starting…</h1><p>This site is not running yet. This page reloads by itself.</p></main></body></html>`

// serveWaiting answers 503, with a page that reloads itself for browsers
func serveWaiting(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", fmt.Sprint(waitingRetry))
	w.Header().Set("Cache-Control", "no-store")
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, "Starting: not running yet", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprintf(w, waitingPage, waitingRetry)
}

// failedMainSession returns the last session of the main branches of the main
// application (see isMainApplication) when it failed to start (nil otherwise)
func (h *Handler) failedMainSession(owner string) *models.Session {
	for _, application := range h.applicationStorage.GetAll() {
		conf := application.GetConfiguration()
		if !isMainApplication(conf, owner) {
			continue
		}
		names := []string{}
		application.WithRLock(func(a *models.Application) {
			for name := range a.BranchesMap {
				names = append(names, name)
			}
		})
		var last *models.Session
		for _, name := range names {
			if !conf.Branches.BranchIsMain(name, h.logger) {
				continue
			}
			if s := h.sessionStorage.GetLastByCheckout(conf.Name, name); s != nil && (last == nil || s.GetCreatedAt().After(last.GetCreatedAt())) {
				last = s
			}
		}
		if last != nil && last.GetStatus() == models.SessionStatusStartFailed {
			// The failures keep their logs
			if failed, err := h.query.GetFailedSession(last.UUID); err == nil {
				return failed
			}
		}
	}
	return nil
}

func getHostURL(full *url.URL) *url.URL {
	url, _ := url.Parse(fmt.Sprintf("%s://%s", full.Scheme, full.Host))
	return url
}

func tryUnzipBody(bodyReader io.Reader) (io.Reader, error) {
	zReader, err := gzip.NewReader(bodyReader)
	if err != nil {
		return nil, fmt.Errorf("error deflating gzip stream: %w", err)
	}

	return zReader, nil
}

var bodyTagPattern = regexp.MustCompile(`<body([^>]*?)>`)

func (h *Handler) buildSessionEnhancerProxy(session *models.Session) proxy.Builder {
	return func(url *url.URL) *httputil.ReverseProxy {
		reverseProxy := proxy.HandleErrors(httputil.NewSingleHostReverseProxy(url), h.logger, session.LogTag())
		// A page that gets the helper is asked with the application's validators only when the
		// browser's copy carries this helper (validators.go): otherwise it comes whole. Who may
		// not read the manager gets a helper of its own (the session without where it runs)
		helperVersion := h.helperVersion(session)
		version := func(r *http.Request) string {
			if mayOnSession(r, session, auth.Manager) {
				return helperVersion
			}
			return helperVersion + "v"
		}
		pages := func(r *http.Request) bool {
			return mayOnSession(r, session, auth.Helper) && strings.Contains(r.Header.Get("Accept"), "text/html")
		}
		director := reverseProxy.Director
		reverseProxy.Director = func(r *http.Request) {
			director(r)
			if pages(r) {
				applicationConditions(version(r), r.Header)
				pageEncoding(r.Header)
			}
		}
		reverseProxy.ModifyResponse = func(r *http.Response) error {
			// The application confirms the browser's copy, which carries this helper
			if r.StatusCode == http.StatusNotModified && pages(r.Request) {
				h.helperValidators(r.Header, version(r.Request), session)
				return nil
			}
			// Only who signed in may see it (its roles): no shared cache keeps it
			if application, checkout := SessionPlace(session); !h.anonymousMay(application, checkout, auth.Use) {
				r.Header.Set("Cache-Control", privateCacheControl(r.Header.Get("Cache-Control")))
			}
			if !strings.Contains(r.Header.Get("Content-Type"), "text/html") {
				return nil
			}
			// The helper is Polo's: who may not have it (the roles' helper) gets the application alone
			if !mayOnSession(r.Request, session, auth.Helper) {
				return nil
			}
			raw, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err != nil {
				h.logger.Warnf("[%s] Error reading the body of %s: %v", session.LogTag(), r.Request.URL.Path, err)
			}

			// A body that says it is gzip but cannot be decoded is passed on as it is
			// (it used to make the read below panic)
			body := raw
			gzipped := false
			if r.Header.Get("Content-Encoding") == "gzip" {
				if decoded, err := gunzip(raw); err != nil {
					h.logger.Warnf("[%s] Error deflating the body of %s: %v", session.LogTag(), r.Request.URL.Path, err)
					setBody(r, raw)
					return nil
				} else {
					body = decoded
					gzipped = true
				}
			}

			conf := session.GetConfiguration()
			data := session.ToOutput()
			if !mayOnSession(r.Request, session, auth.Manager) {
				data = data.WithoutRuntime()
			}
			// Its Logs opens the build page: for who may watch the session
			helper := renderHelper(h.static.GetSessionHelperContent(), data, conf.Helper, mayOnSession(r.Request, session, auth.Watch))
			page := injectHelper(string(body), helper, conf.Helper.Injection.Always, conf.CompiledHelperInjectionPatterns(), r.Request.URL.Path)
			if page != string(body) {
				// The application's validators are of the page without the helper
				h.helperValidators(r.Header, version(r.Request), session)
			}

			if gzipped {
				if zipped, _, err := tryZipBody(page); err != nil {
					r.Header.Del("Content-Encoding")
					h.logger.Warnf("[%s] Cannot deflate the body of %s back: %v", session.LogTag(), r.Request.URL.Path, err)
				} else {
					zippedBytes, _ := io.ReadAll(zipped)
					setBody(r, zippedBytes)
					return nil
				}
			}
			setBody(r, []byte(page))
			return nil
		}
		return reverseProxy
	}
}

func setBody(r *http.Response, body []byte) {
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.Header["Content-Length"] = []string{fmt.Sprint(len(body))}
}

func gunzip(data []byte) ([]byte, error) {
	reader, err := tryUnzipBody(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

// renderHelper fills the helper template with the session (as base64 JSON), its position, what
// it shows of the session replacing this one (helper.activity) and whether it leads to the
// build log (logs)
func renderHelper(template string, session output.Session, conf models.Helper, logs bool) string {
	serializedSession, err := json.Marshal(session)
	if err != nil {
		serializedSession = []byte(`{}`)
	}
	// The JSON travels as base64, so it is not escaped any further: escaped backslashes
	// used to be doubled here, so a backslash in a commit message (C:\path) came out as two
	helper := strings.ReplaceAll(template, "%%currentSession%%", base64.StdEncoding.EncodeToString(serializedSession))
	positionX, positionY := conf.Position.GetStyle()
	helper = strings.ReplaceAll(helper, "SESSION_HELPER_X", positionX)
	helper = strings.ReplaceAll(helper, "SESSION_HELPER_Y", positionY)
	helper = strings.ReplaceAll(helper, "SESSION_HELPER_ACTIVITY", string(conf.Activity.Mode()))
	helper = strings.ReplaceAll(helper, "SESSION_HELPER_LOGS", strconv.FormatBool(logs))
	return helper
}

// pageEncoding asks the application for a page Polo can read to add the helper: gzip (which
// it decodes and encodes again) when the browser takes it, else no encoding. A page in another
// encoding (br, zstd) used to pass through without the helper, its <body> out of sight
func pageEncoding(header http.Header) {
	if acceptsGzip(header.Get("Accept-Encoding")) {
		header.Set("Accept-Encoding", "gzip")
	} else {
		header.Del("Accept-Encoding")
	}
}

// acceptsGzip tells whether an Accept-Encoding takes gzip: named, or *, without q=0
func acceptsGzip(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "x-gzip" && coding != "*" {
			continue
		}
		q := 1.0
		for _, param := range strings.Split(params, ";") {
			if name, value, ok := strings.Cut(strings.TrimSpace(param), "="); ok && strings.EqualFold(strings.TrimSpace(name), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
					q = parsed
				}
			}
		}
		if q > 0 {
			return true
		}
	}
	return false
}

// injectHelper inserts helper right after the <body> tag of page.
// A page without one is wrapped in a <body> holding the helper when injection is forced
// (always) or when path matches one of the patterns; it is left alone otherwise.
func injectHelper(page string, helper string, always bool, patterns []*regexp.Regexp, path string) string {
	if bodyIndex := bodyTagPattern.FindStringIndex(page); len(bodyIndex) > 1 {
		return page[:bodyIndex[1]] + helper + page[bodyIndex[1]:]
	}
	replace := always
	for _, pattern := range patterns {
		if replace {
			break
		}
		replace = pattern.MatchString(path)
	}
	if replace {
		return "<body>" + helper + page + "</body>"
	}
	return page
}

func tryZipBody(body string) (io.Reader, int, error) {
	var zipBuffer bytes.Buffer
	zw := gzip.NewWriter(&zipBuffer)
	_, err := zw.Write([]byte(body))
	if err != nil {
		return nil, 0, fmt.Errorf("error writing deflated content: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, 0, fmt.Errorf("error closing deflating writer: %w", err)
	}
	return &zipBuffer, zipBuffer.Len(), nil
}

// urlMatch is what a smart URL (/s/, /p/, /f/) leads to
type urlMatch struct {
	session  *models.Session
	path     string
	redirect bool
	// denied: nothing runs there, and the sender may not start it; application and checkout
	// are what the URL named (for the access of a visitor)
	denied                bool
	application, checkout string
}

func (h *Handler) tryGetSessionByRequestURL(req *http.Request) urlMatch {
	withQuery := func(path string) string {
		if req.URL.RawQuery != "" {
			return path + "?" + req.URL.RawQuery
		}
		return path
	}
	denied := func(application, checkout string) urlMatch {
		return urlMatch{denied: true, application: application, checkout: checkout}
	}
	// Who may not build (the roles) gets the sessions running already, never new ones
	canBuild := func(application string, checkout string) bool {
		return auth.Can(req, application, checkout, auth.Build)
	}
	if strings.HasPrefix(req.URL.Path, "/s/") {
		if checkout, application, path, found, foundSession := h.query.GetMatchingCheckoutBySmartUrl(req.URL.Path[3:]); found {
			if foundSession != nil {
				return urlMatch{session: foundSession, path: withQuery(path), redirect: true}
			}
			if !canBuild(application, checkout) {
				return denied(application, checkout)
			}
			result, err := h.request.NewSession(checkout, application, false)
			if err != nil {
				return urlMatch{}
			}
			return urlMatch{session: result.Session, path: withQuery(path), redirect: true}
		}
	} else if strings.HasPrefix(req.URL.Path, "/p/") {
		if checkout, application, path, found := h.query.GetMatchingCheckoutByPermalink(req.URL.Path[3:]); found {
			if !canBuild(application, checkout) {
				if session := h.aliveSession(checkout, application); session != nil {
					return urlMatch{session: session, path: withQuery(path), redirect: true}
				}
				return denied(application, checkout)
			}
			result, err := h.request.NewSession(checkout, application, true)
			if err != nil {
				return urlMatch{}
			}
			return urlMatch{session: result.Session, path: withQuery(path), redirect: true}
		}
	} else if strings.HasPrefix(req.URL.Path, "/f/") {
		if checkout, application, path, found := h.query.GetMatchingCheckoutByForwardLink(req.URL.Path[3:]); found {
			var session *models.Session
			if canBuild(application, checkout) {
				result, err := h.request.NewSession(checkout, application, false)
				if err != nil {
					return urlMatch{}
				}
				session = result.Session
			} else if session = h.aliveSession(checkout, application); session == nil {
				return denied(application, checkout)
			}
			// Override request path, in order to hide proxy segment
			req.URL.Path = path
			return urlMatch{session: session, path: withQuery(path)}
		}
	}
	return urlMatch{}
}

// aliveSession returns the alive session of a checkout (a branch, a tag or a commit)
func (h *Handler) aliveSession(checkout string, applicationName string) *models.Session {
	application := h.applicationStorage.Get(applicationName)
	if application == nil {
		return nil
	}
	if session := h.sessionStorage.GetAliveApplicationSessionByCheckout(checkout, application); session != nil {
		return session
	}
	commitID := checkout
	if hash, _, found := application.LookupCheckout(checkout); found {
		commitID = hash
	}
	return h.sessionStorage.GetAliveApplicationSessionByCommitID(commitID, application)
}

// forbidden answers a viewer asking for a session nobody started
func forbidden(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprint(w, `<!doctype html><title>Not started</title><p>This session is not running, and only builders may start sessions.</p><p><a href="/_polo_/">Polo</a></p>`)
}

// findForwardRules returns the rules of the first forward matching the request,
// or the default ones. The forwards come from the session configuration,
// so the ones of a matching branch apply.
func (h *Handler) findForwardRules(req *http.Request, session *models.Session) (ForwardRules, error) {
	conf := session.GetConfiguration()

	defaultForward, err := BuildDefaultForwardRules(&conf, session.Variables, h.logger)
	if err != nil {
		return nil, err
	}

	for _, compiledPattern := range conf.CompiledForwardPatterns() {
		if compiledPattern.Pattern.MatchString(req.URL.Path) {
			forward, err := BuildForwardRules(req, compiledPattern, &conf, session.Variables, h.logger)
			if err != nil {
				return defaultForward, nil
			}
			return forward, nil
		}
	}
	return defaultForward, nil
}

// TrackSession adds the session tracking cookie
// to the HTTP response
func TrackSession(res http.ResponseWriter, session *models.Session) {

	cookie := http.Cookie{
		Name:     "PoloSession",
		Value:    session.UUID,
		Path:     "/",
		MaxAge:   60 * 60 * 24,
		HttpOnly: true,
	}

	http.SetCookie(res, &cookie)
}

// UntrackSession removes the session tracking cookie
// from the HTTP response
func UntrackSession(res http.ResponseWriter) {
	cookie := http.Cookie{
		Name:     "PoloSession",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	}

	http.SetCookie(res, &cookie)
}

func temporaryRedirect(res http.ResponseWriter, location string) {
	res.Header().Add("Location", location)
	res.WriteHeader(307)
}
