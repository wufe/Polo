package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/logging"
)

// closedURL is the URL of a server that is not running anymore
func closedURL(t *testing.T) *url.URL {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(server.URL)
	server.Close()
	return u
}

// HandleErrors answers as httputil.ReverseProxy does without an ErrorHandler
func TestHandleErrorsAnswersAsTheDefaultHandler(t *testing.T) {
	failing := errors.New("modify failed")
	cases := []struct {
		name    string
		method  string
		target  func(t *testing.T) *url.URL
		modify  func(*http.Response) error
		warning string
	}{
		{"session down", http.MethodGet, closedURL, nil, "WARN  [ibis 3f6cd9c1] Proxy error on GET /page: dial tcp"},
		{"modify response failed", http.MethodGet, func(t *testing.T) *url.URL {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") }))
			t.Cleanup(server.Close)
			u, _ := url.Parse(server.URL)
			return u
		}, func(*http.Response) error { return failing }, "WARN  [ibis 3f6cd9c1] Proxy error on GET /page: modify failed"},
		{"connect", http.MethodConnect, closedURL, nil, "WARN  [ibis 3f6cd9c1] Proxy error on CONNECT /page: client sent unsupported CONNECT request"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target := c.target(t)

			standard := httputil.NewSingleHostReverseProxy(target)
			standard.ErrorLog = log.New(io.Discard, "", 0)
			standard.ModifyResponse = c.modify
			want := httptest.NewRecorder()
			standard.ServeHTTP(want, httptest.NewRequest(c.method, "/page", nil))

			var out bytes.Buffer
			handled := HandleErrors(httputil.NewSingleHostReverseProxy(target), logging.New(&out, slog.LevelInfo), "ibis 3f6cd9c1")
			handled.ModifyResponse = c.modify
			got := httptest.NewRecorder()
			handled.ServeHTTP(got, httptest.NewRequest(c.method, "/page", nil))

			if got.Code != want.Code || got.Body.String() != want.Body.String() || want.Code == http.StatusOK {
				t.Fatalf("got %d %q, the default handler %d %q", got.Code, got.Body, want.Code, want.Body)
			}
			if !strings.Contains(out.String(), c.warning) {
				t.Fatalf("no %q in the log:\n%s", c.warning, out.String())
			}
		})
	}
}

// A request its client cancelled is no error: debug level, and the same answer
func TestHandleErrorsLogsCancelledRequestsAtDebug(t *testing.T) {
	var out bytes.Buffer
	logger := logging.New(&out, slog.LevelInfo)
	handled := HandleErrors(httputil.NewSingleHostReverseProxy(closedURL(t)), logger, "ibis 3f6cd9c1")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	recorder := httptest.NewRecorder()
	handled.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/reload", nil).WithContext(ctx))
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("status = %d", recorder.Code)
	}
	if out.Len() != 0 {
		t.Fatalf("a cancelled request was logged at info level or above:\n%s", out.String())
	}

	logging.EnableDebug(logger)
	ErrorHandler(logger, "ibis 3f6cd9c1")(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/reload", nil), context.Canceled)
	if !strings.Contains(out.String(), "DEBUG [ibis 3f6cd9c1] GET /reload: cancelled by the client") {
		t.Fatalf("log:\n%s", out.String())
	}
}

// What the proxy logs on its own (a body broken while being copied) goes through Polo's logger
func TestHandleErrorsSetsTheErrorLog(t *testing.T) {
	var out bytes.Buffer
	handled := HandleErrors(httputil.NewSingleHostReverseProxy(closedURL(t)), logging.New(&out, slog.LevelInfo), "vite")
	handled.ErrorLog.Printf("httputil: ReverseProxy read error during body copy: %v", io.ErrUnexpectedEOF)
	if !strings.Contains(out.String(), "WARN  [vite] httputil: ReverseProxy read error during body copy: unexpected EOF") {
		t.Fatalf("log:\n%s", out.String())
	}
}
