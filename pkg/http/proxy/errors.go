package proxy

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"

	"github.com/wufe/polo/pkg/logging"
)

// HandleErrors sends the errors of p through Polo's logger, as "[tag] ..." (tag names what p
// serves: "ibis 3f6cd9c1" for a session), instead of the standard log package.
// The answers do not change: 502 Bad Gateway without a body, as the default handler of
// httputil.ReverseProxy gives, and 405 to a CONNECT request.
// A request its client cancelled (a reload, a closed tab) is no error: it is logged at debug level.
func HandleErrors(p *httputil.ReverseProxy, log logging.Logger, tag string) *httputil.ReverseProxy {
	p.ErrorHandler = ErrorHandler(log, tag)
	// What the proxy logs without calling ErrorHandler (a body broken while being copied)
	p.ErrorLog = logging.NewStandardLogger(log, slog.LevelWarn, "["+tag+"] ")
	return p
}

// ErrorHandler is the ErrorHandler of HandleErrors
func ErrorHandler(log logging.Logger, tag string) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		if errors.Is(err, context.Canceled) || errors.Is(r.Context().Err(), context.Canceled) {
			log.Debugf("[%s] %s %s: cancelled by the client", tag, r.Method, r.URL.Path)
		} else {
			log.Warnf("[%s] Proxy error on %s %s: %s", tag, r.Method, r.URL.Path, err)
		}
		// httputil.ReverseProxy answers a CONNECT request with 405 when it has no ErrorHandler
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}
}
