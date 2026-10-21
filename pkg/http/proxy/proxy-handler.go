package proxy

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

// DevServer is where the client is served from in development (services.DevServer)
type DevServer interface {
	// URL waits for the server to start; it is empty when there is none
	URL() string
}

type Handler struct {
	isDev         bool
	devServer     DevServer
	log           logging.Logger
	configuration *models.RootConfiguration
}

type Builder func(url *url.URL) *httputil.ReverseProxy

var DefaultReverseProxy Builder = func(url *url.URL) *httputil.ReverseProxy {
	return httputil.NewSingleHostReverseProxy(url)
}

func NewHandler(environment utils.Environment, logger logging.Logger, configuration *models.RootConfiguration, devServer DevServer) *Handler {
	s := &Handler{
		isDev:         environment.IsDev(),
		devServer:     devServer,
		log:           logger,
		configuration: configuration,
	}
	return s
}

// ServeDevServer proxies the request to the Vite dev server (websockets included: the HMR socket),
// writing the manager configuration into manager.html
func (s *Handler) ServeDevServer(w http.ResponseWriter, r *http.Request) {
	target := ""
	if s.devServer != nil {
		target = s.devServer.URL()
	}
	if target == "" {
		http.Error(w, "The Vite dev server is not running (see the logs of Polo)", http.StatusServiceUnavailable)
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		s.log.Errorf("Error creating target url: %s", err.Error())
		http.Error(w, "Invalid dev server URL", http.StatusInternalServerError)
		return
	}
	proxy := HandleErrors(DefaultReverseProxy(u), s.log, "vite")
	if strings.HasSuffix(r.URL.Path, "/manager.html") {
		// The configuration goes into the page: a cached copy would not have it
		r.Header.Del("If-None-Match")
		r.Header.Del("If-Modified-Since")
		proxy.ModifyResponse = func(response *http.Response) error {
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				return fmt.Errorf("error reading the response body: %w", err)
			}
			body, err = s.configuration.InjectManagerConfiguration(body)
			if err != nil {
				return fmt.Errorf("error serializing configuration: %w", err)
			}
			response.Body = io.NopCloser(bytes.NewReader(body))
			response.ContentLength = int64(len(body))
			response.Header.Set("Content-Length", fmt.Sprint(len(body)))
			response.Header.Del("ETag")
			return nil
		}
	}
	s.Serve(proxy)(w, r)
}

func (s *Handler) Serve(proxy *httputil.ReverseProxy) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}
}
