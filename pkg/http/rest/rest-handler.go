package rest

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/julienschmidt/httprouter"
	response_builder "github.com/wufe/polo/internal/rest/response-builder"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/events"
	"github.com/wufe/polo/pkg/http/proxy"
	"github.com/wufe/polo/pkg/http/routing"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/models/output"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/utils"
)

type Handler struct {
	isDev  bool
	Router *httprouter.Router
	// Handler is the router behind the authentication
	Handler http.Handler
	r       *response_builder.ResponseBuilder
	query   *services.QueryService
	// mcp: Polo serves its MCP server (the account page says how to reach it)
	mcp bool
	// subApplications are the templates and what they make (nil: none)
	subApplications *services.SubApplications
}

// WithMCP tells that Polo serves its MCP server
func (h *Handler) WithMCP() {
	h.mcp = true
}

func NewHandler(
	environment utils.Environment,
	static *services.StaticService,
	routing *routing.Handler,
	proxy *proxy.Handler,
	query *services.QueryService,
	request *services.RequestService,
	graph *services.GraphService,
	notes *services.NotesService,
	hub *events.Hub,
	health *services.Health,
	authenticator *auth.Authenticator,
	logger logging.Logger,
) *Handler {
	router := httprouter.New()

	h := &Handler{
		isDev:  environment.IsDev(),
		Router: router,
		r:      response_builder.NewResponseBuilder(logger),
		query:  query,
	}

	router.GET("/_polo_/", h.getManager(static, proxy))
	router.GET("/_polo_/session/*catchall", h.getManager(static, proxy))
	// The sign-in page and the setup of the first admin: the auth middleware lets them through
	router.GET("/_polo_/auth/login", h.getManager(static, proxy))
	router.GET(auth.SetupPage, h.getManager(static, proxy))
	// The users (admins) and one's own account
	router.GET("/_polo_/admin", h.getManager(static, proxy))
	router.GET("/_polo_/admin/*catchall", h.getManager(static, proxy))
	router.GET("/_polo_/account", h.getManager(static, proxy))
	router.GET("/_polo_/api/status", h.getStatusData(query))
	router.POST("/_polo_/api/session/", h.addSession(request))
	// TODO: Updated these routes to /sessions/failed/... after this PR gets merged
	// https://github.com/julienschmidt/httprouter/pull/329
	router.GET("/_polo_/api/failed/:uuid", h.getFailedSession(query))
	router.GET("/_polo_/api/failed/:uuid/logs", h.getFailedSessionLogs(query))
	router.POST("/_polo_/api/failed/:uuid/ack", h.markFailedSessionAsAcknowledged(query))
	router.GET("/_polo_/api/session/:uuid", h.getSession(query))
	router.DELETE("/_polo_/api/session/:uuid", h.deleteSession(request))
	router.GET("/_polo_/api/session/:uuid/status", h.getSessionStatus(query))
	router.GET("/_polo_/api/session/:uuid/status/integrations", h.getSessionIntegrationsStatus(query))
	router.GET("/_polo_/api/session/:uuid/healthcheck", h.getSessionHealthcheck(query))
	router.POST("/_polo_/api/session/:uuid/track", h.trackSession(query))
	// A held session (recycle.replace: confirm): switch to it
	router.POST("/_polo_/api/session/:uuid/confirm", h.confirmSession(request))
	router.DELETE("/_polo_/api/session/:uuid/track", h.untrackSession())
	router.GET("/_polo_/api/session/:uuid/logs/:last_log", h.getSessionLogsAndStatus(query))
	router.GET("/_polo_/api/session/:uuid/logs", h.getSessionPTY(query, logger))
	router.GET("/_polo_/api/session/:uuid/metrics", h.getSessionMetrics(query))
	h.registerNotes(router, query, notes)
	h.registerUsers(router, authenticator)
	h.registerAccess(router, authenticator)
	// The manager's board: the history of the refs, a fetch on demand, any commit by its ID
	router.GET("/_polo_/api/application/:name/graph", h.getApplicationGraph(graph))
	router.GET("/_polo_/api/application/:name/commit/:id", h.getApplicationCommit(graph))
	router.POST("/_polo_/api/application/:name/fetch", h.fetchApplication(request))
	router.GET("/_polo_/api/events", h.streamEvents(hub))
	router.GET("/_polo_/api/ping", h.ping())
	router.GET("/_polo_/api/healthz", h.ping())
	router.GET("/_polo_/api/readyz", h.readyz(health))
	if !environment.IsDev() {
		router.GET("/_polo_/public/*filepath", h.serveStatic(static))
	}

	router.NotFound = routing.RouteReverseProxyRequests()
	h.Handler = authenticator.Middleware(router)

	return h
}

func (h *Handler) getManager(static *services.StaticService, proxy *proxy.Handler) func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
	return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		if h.isDev {
			r.URL.Path = "/_polo_/public/manager.html"
			proxy.ServeDevServer(w, r)
		} else {
			m := static.GetManager()
			w.WriteHeader(200)
			w.Write(m)
		}
	}
}

func (h *Handler) getStatusData(query *services.QueryService) httprouter.Handle {
	return func(rw http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(rw)

		applications := models.MapApplications(query.GetAllApplications())
		sessions := models.MapSessions(query.GetAllAliveSessions())

		unacknowledged := models.MapSessions(query.GetFailedSessions())
		acknowledged := models.MapSessions(query.GetSeenFailedSessions())

		write(h.r.Ok(StatusDataResponseObject{
			Applications: applications,
			Sessions:     sessions,
			Failures: StatusDataFailuresResponseObject{
				Unacknowledged: unacknowledged,
				Acknowledged:   acknowledged,
			},
		}))
	}
}

func (h *Handler) getSession(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		session := query.GetAliveSession(uuid)

		var content []byte
		var status int
		if session == nil {
			// Mapping a nil session panicked
			content, status = h.r.NotFound()
		} else {
			content, status = h.r.Ok(sessionFor(r, session.ToOutput()))
		}

		w.Header().Add("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write(content)
	}
}

// sessionFor is a session as the request may read it: who may not read the manager (the visitors,
// an API key without manager) follows its build, not where it runs (WithoutRuntime)
func sessionFor(r *http.Request, session output.Session) output.Session {
	if auth.Can(r, session.ApplicationName, session.Checkout, auth.Manager) {
		return session
	}
	return session.WithoutRuntime()
}

func (h *Handler) confirmSession(request *services.RequestService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		if application, checkout, _ := h.place(p.ByName("uuid")); !auth.Can(r, application, checkout, auth.Build) {
			h.notAllowed(w, r, "only who may build here switches sessions")
			return
		}
		switch err := request.ConfirmSession(p.ByName("uuid")); err {
		case nil:
			write(h.r.Ok(nil))
		case services.ErrSessionNotFound:
			write(h.r.NotFound())
		default:
			write(h.r.Conflict(err.Error()))
		}
	}
}

func (h *Handler) getSessionStatus(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		age, err := query.GetSessionStatus(uuid)
		application, checkout, _ := h.place(uuid)
		if !auth.Can(r, application, checkout, auth.Build) {
			// Who may not switch: the session waiting to replace theirs is not theirs to know
			age.PendingReplacement = ""
		}
		// What replaces the session is for its helper; its build (the session, the command it
		// runs) for who may watch it
		if age.Activity != nil {
			if !auth.Can(r, application, checkout, auth.Helper) {
				age.Activity = nil
			} else if !auth.Can(r, application, checkout, auth.Watch) {
				age.Activity.Session = ""
				age.Activity.Step, age.Activity.Steps, age.Activity.Command = 0, 0, ""
			}
		}

		var c []byte
		var s int

		if err != nil {
			c, s = h.r.NotFound()
		} else {
			c, s = h.r.Ok(age)
		}

		w.Header().Add("Content-Type", "application/json")
		w.WriteHeader(s)
		w.Write(c)
	}
}

func (h *Handler) getSessionHealthcheck(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		healthcheck, err := query.GetSessionHealthcheck(p.ByName("uuid"))
		if err != nil {
			write(h.r.NotFound())
			return
		}
		write(h.r.Ok(healthcheck))
	}
}

func (h *Handler) getSessionIntegrationsStatus(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		integrationsStatus, err := query.GetSessionIntegrationsStatus(uuid)

		var c []byte
		var s int

		if err != nil {
			c, s = h.r.NotFound()
		} else {
			c, s = h.r.Ok(integrationsStatus)
		}

		w.Header().Add("Content-Type", "application/json")
		w.WriteHeader(s)
		w.Write(c)
	}
}

func (h *Handler) getSessionLogsAndStatus(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		lastLogUUID := p.ByName("last_log")
		logs, status, err := query.GetSessionLogsAndStatus(uuid, lastLogUUID)

		var c []byte
		var s int

		if err != nil {
			c, s = h.r.NotFound()
		} else {
			c, s = h.r.Ok(struct {
				Logs   []models.Log         `json:"logs"`
				Status models.SessionStatus `json:"status"`
			}{
				Logs:   h.readableLogs(r, uuid, logs),
				Status: status,
			})
		}

		w.Header().Add("Content-Type", "application/json")
		w.WriteHeader(s)
		w.Write(c)
	}
}

const (
	// ttyPingPeriod is how often the terminal stream pings the browser
	ttyPingPeriod = 10 * time.Second
	// ttyPongWait is how long the stream waits for any message, pongs included,
	// before considering the browser gone
	ttyPongWait = 3 * ttyPingPeriod
	// ttyWriteWait bounds a single write to the browser
	ttyWriteWait = 10 * time.Second
)

func (h *Handler) getSessionPTY(query *services.QueryService, logger logging.Logger) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		tty, _, err := query.GetSessionTTY(uuid)

		if err != nil {
			logger.Errorf("Error retrieving session TTY: %s", err)
			c, s := h.r.NotFound()
			w.Header().Add("Content-Type", "application/json")
			w.WriteHeader(s)
			w.Write(c)
			return
		}
		defer tty.Close()

		if _, err := tty.Seek(0, io.SeekStart); err != nil {
			logger.Errorf("Error seeking TTY output: %s", err)
			c, s := h.r.ServerError(err)
			w.Header().Add("Content-Type", "application/json")
			w.WriteHeader(s)
			w.Write(c)
			return
		}

		streamTTY(w, r, tty, logger)
	}
}

// The default CheckOrigin accepts only pages served by Polo itself (or clients
// sending no Origin): any site could read the build logs before
var ttyUpgrader = websocket.Upgrader{}

// streamTTY upgrades the request to a WebSocket and streams the terminal output
// to it, until the output ends or the client goes away. It closes tty.
func streamTTY(w http.ResponseWriter, r *http.Request, tty utils.TTY, logger logging.Logger) {
	defer tty.Close()
	connection, err := ttyUpgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Debugf("error while upgrading the connection: %s", err)
		return
	}
	// A hijacked connection is not closed by the HTTP server
	defer connection.Close()

	// stop ends the stream: closing the tty reader wakes up the read below
	done := make(chan struct{})
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			close(done)
			tty.Close()
		})
	}
	defer stop()

	var writeMutex sync.Mutex
	write := func(messageType int, data []byte) error {
		writeMutex.Lock()
		defer writeMutex.Unlock()
		connection.SetWriteDeadline(time.Now().Add(ttyWriteWait))
		return connection.WriteMessage(messageType, data)
	}

	// keepalive
	connection.SetReadDeadline(time.Now().Add(ttyPongWait))
	connection.SetPongHandler(func(string) error {
		connection.SetReadDeadline(time.Now().Add(ttyPongWait))
		return nil
	})
	go func() {
		ticker := time.NewTicker(ttyPingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := write(websocket.PingMessage, []byte("keepalive")); err != nil {
					logger.Debug("failed to write ping message")
					stop()
					return
				}
			}
		}
	}()

	// tty << xterm.js
	go func() {
		defer stop()
		for {
			messageType, data, err := connection.ReadMessage()
			if err != nil {
				logger.Debugf("terminal stream closed by the client: %s", err)
				return
			}
			connection.SetReadDeadline(time.Now().Add(ttyPongWait))

			dataBuf := bytes.Trim(data, "\x00")

			// handle resizing
			if messageType == websocket.BinaryMessage && len(dataBuf) > 0 && dataBuf[0] == 1 {
				ttySize := utils.TTYSize{}
				resizeMessage := bytes.Trim(dataBuf[1:], " \n\r\t\x00\x01")
				if err := json.Unmarshal(resizeMessage, &ttySize); err != nil {
					logger.Errorf("failed to unmarshal received size message '%s': %s", string(resizeMessage), err)
					continue
				}

				tty.Resize(ttySize)
			}
		}
	}()

	// tty >> xterm.js, until the output ends (the session is gone) or the client leaves
	buffer := make([]byte, 32*1024)
	for {
		n, err := tty.Read(buffer)
		if n > 0 {
			if err := write(websocket.BinaryMessage, buffer[:n]); err != nil {
				logger.Debugf("error writing message to websocket: %s", err)
				return
			}
		}
		if err != nil {
			select {
			case <-done:
			default:
				// The output ended: say goodbye properly
				writeMutex.Lock()
				connection.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(ttyWriteWait))
				writeMutex.Unlock()
			}
			logger.Debug("closing websocket connection")
			return
		}
	}
}

func (h *Handler) trackSession(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		session := query.GetAliveSession(uuid)

		var c []byte
		var s int

		if session == nil {
			c, s = h.r.NotFound()
		} else {
			routing.TrackSession(w, session)
			c, s = h.r.Ok(nil)
		}

		w.Header().Add("Content-Type", "application/json")
		w.WriteHeader(s)
		w.Write(c)
	}
}

func (h *Handler) untrackSession() httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {

		routing.UntrackSession(w)

		c, s := h.r.Ok(nil)

		w.Header().Add("Content-Type", "application/json")
		w.WriteHeader(s)
		w.Write(c)
	}
}

func (h *Handler) addSession(req *services.RequestService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {

		write := h.r.Write(w)

		// Decoding body
		input := &struct {
			Checkout        string `json:"checkout"`
			ApplicationName string `json:"applicationName"`
		}{}
		err := json.NewDecoder(r.Body).Decode(input)
		if err != nil {
			write(h.r.BadRequest())
			return
		}
		if !auth.Can(r, input.ApplicationName, input.Checkout, auth.Build) {
			h.notAllowed(w, r, "only who may build here creates sessions")
			return
		}

		response, err := req.NewSession(input.Checkout, input.ApplicationName, false)
		if err != nil {
			if err == services.ErrApplicationNotFound {
				write(h.r.NotFound())
				return
			}

			write(h.r.ServerError(err.Error()))
			return
		}
		write(h.r.Ok(response.Session.ToOutput()))
	}
}

func (h *Handler) getApplicationGraph(graph *services.GraphService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		result, err := graph.Graph(p.ByName("name"))
		switch {
		case err == services.ErrApplicationNotFound:
			write(h.r.NotFound())
		case err != nil:
			write(h.r.ServerError(err.Error()))
		default:
			write(h.r.Ok(result))
		}
	}
}

func (h *Handler) getApplicationCommit(graph *services.GraphService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		commit, err := graph.Commit(p.ByName("name"), p.ByName("id"))
		if err != nil {
			write(h.r.NotFound())
			return
		}
		write(h.r.Ok(commit))
	}
}

func (h *Handler) fetchApplication(req *services.RequestService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		if !auth.Can(r, p.ByName("name"), "", auth.Build) {
			h.notAllowed(w, r, "only who may build here fetches the application")
			return
		}
		if err := req.Fetch(p.ByName("name")); err != nil {
			write(h.r.NotFound())
			return
		}
		write(h.r.Ok(nil))
	}
}

func (h *Handler) deleteSession(req *services.RequestService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")

		write := h.r.Write(w)
		if application, checkout, _ := h.place(uuid); !auth.Can(r, application, checkout, auth.Build) {
			h.notAllowed(w, r, "only who may build here deletes sessions")
			return
		}

		err := req.SessionDeletion(uuid)
		if err != nil {
			switch err {
			case services.ErrSessionNotFound:
				write(h.r.NotFound())
				return
			case services.ErrSessionIsNotAlive:
				write(h.r.ServerError(err.Error()))
				return
			}
		}

		write(h.r.Ok(nil))
	}
}

func (h *Handler) getFailedSession(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		write := h.r.Write(w)
		session, err := query.GetFailedSession(uuid)
		if err != nil {
			write(h.r.NotFound())
		} else {
			write(h.r.Ok(sessionFor(r, session.ToOutput())))
		}
	}
}

func (h *Handler) getFailedSessionLogs(query *services.QueryService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		write := h.r.Write(w)
		logs, err := query.GetFailedSessionLogs(uuid)

		if err != nil {
			write(h.r.NotFound())
		} else {
			write(h.r.Ok(h.readableLogs(r, uuid, logs)))
		}
	}
}

// readableLogs are the logs of a session the sender of the request may read: its build
// only, unless they may read the application's logs too
func (h *Handler) readableLogs(r *http.Request, uuid string, logs []models.Log) []models.Log {
	if application, checkout, _ := h.place(uuid); auth.Can(r, application, checkout, auth.Logs) {
		return logs
	}
	return models.WithoutApplicationLogs(logs)
}

// place is the application and the checkout of a session, alive, dead or failed
func (h *Handler) place(uuid string) (application string, checkout string, found bool) {
	session := h.query.GetSession(uuid)
	if session == nil {
		if failed, err := h.query.GetFailedSession(uuid); err == nil {
			session = failed
		}
	}
	if session == nil {
		return "", "", false
	}
	application, checkout = routing.SessionPlace(session)
	return application, checkout, true
}

// notAllowed answers a request its sender may not send: a sign-in for a visitor, 403 otherwise
func (h *Handler) notAllowed(w http.ResponseWriter, r *http.Request, reason string) {
	if auth.FromRequest(r) == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="polo"`)
		h.r.Write(w)(h.r.BuildResponse(response_builder.ResponseObjectWithFailingReason{ResponseObject: response_builder.ResponseObject{Message: "Sign in required"}, Reason: "unauthorized"}, http.StatusUnauthorized))
		return
	}
	h.r.Write(w)(h.r.Forbidden(reason))
}

func (h *Handler) markFailedSessionAsAcknowledged(query *services.QueryService) httprouter.Handle {
	return func(rw http.ResponseWriter, r *http.Request, p httprouter.Params) {
		uuid := p.ByName("uuid")
		write := h.r.Write(rw)

		query.MarkFailedSessionAsSeen(uuid)

		write(h.r.Ok(nil))
	}
}

// getSessionMetrics returns how long each step of the build of an alive session took,
// in milliseconds. It was part of the "pro" build, served as it was there.
func (h *Handler) getSessionMetrics(query *services.QueryService) httprouter.Handle {
	type metric struct {
		Object   string `json:"object"`
		Duration int    `json:"duration"`
	}
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		metrics, err := query.GetSessionMetrics(p.ByName("uuid"))
		if err != nil {
			write(h.r.NotFound())
			return
		}
		ret := []metric{}
		for _, m := range metrics {
			ret = append(ret, metric{
				Object:   m.Object,
				Duration: int(m.Duration / time.Millisecond),
			})
		}
		write(h.r.Ok(ret))
	}
}

// eventsKeepAlive is how often the event stream sends a comment, so that proxies keep it open
const eventsKeepAlive = 15 * time.Second

// streamEvents streams application and session events as Server-Sent Events:
// one JSON object per message ({"type","kind","application","session","checkout","status","at"}).
// Clients refetch what changed; a client that falls behind loses events, not the connection.
func (h *Handler) streamEvents(hub *events.Hub) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		flusher, ok := w.(http.Flusher)
		if !ok || hub == nil {
			h.r.Write(w)(h.r.ServerError("streaming not supported"))
			return
		}
		subscription, stop := hub.Subscribe(64)
		defer stop()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "retry: 3000\n: connected\n\n")
		flusher.Flush()

		keepAlive := time.NewTicker(eventsKeepAlive)
		defer keepAlive.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case event, open := <-subscription:
				if !open {
					return
				}
				data, err := json.Marshal(event)
				if err != nil {
					continue
				}
				fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
			case <-keepAlive.C:
				fmt.Fprint(w, ": keep-alive\n\n")
				flusher.Flush()
			}
		}
	}
}

func (h *Handler) ping() func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
	return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		w.Header().Add("Content-Type", "text/plain")
		w.WriteHeader(200)
		w.Write([]byte("pong"))
	}
}

// readyz answers 200 once the applications and sessions are loaded, 503 before and while shutting down
func (h *Handler) readyz(health *services.Health) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Cache-Control", "no-store")
		if ready, reason := health.Ready(); !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("not ready: " + reason))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ready"))
	}
}

func (h *Handler) serveStatic(st *services.StaticService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if !h.isDev {

			//fileServer := http.FileServer(st.FileSystem)
			fileServer := http.FileServer(http.FS(st.FileSystem))

			w.Header().Set("Cache-Control", "public, max-age=604800, immutable")

			r.URL.Path = p.ByName("filepath")
			w.Header().Add("Vary", "Accept-Encoding")
			if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				fileServer.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			defer gz.Close()
			fileServer.ServeHTTP(&GzipResponseWriter{Writer: gz, ResponseWriter: w}, r)
		}
	}
}

type StatusDataResponseObject struct {
	Applications []output.Application             `json:"applications"`
	Sessions     []output.Session                 `json:"sessions"`
	Failures     StatusDataFailuresResponseObject `json:"failures"`
}

type StatusDataFailuresResponseObject struct {
	Unacknowledged []output.Session `json:"unacknowledged"`
	Acknowledged   []output.Session `json:"acknowledged"`
}
