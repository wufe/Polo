package proxy

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

type devEnvironment struct{ utils.Environment }

func (devEnvironment) IsDev() bool { return true }

type fixedDevServer string

func (f fixedDevServer) URL() string { return string(f) }

// The page Vite serves: the React refresh preamble has "{}" too
const viteManager = `<script type="module">window.$RefreshReg$ = () => {};</script>` +
	`<script>window.configuration = {};</script>`

func newDevProxy(t *testing.T, vite http.Handler) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(vite)
	t.Cleanup(upstream.Close)
	configuration := &models.RootConfiguration{}
	configuration.Global.FeaturesPreview.AdvancedTerminalOutput = true
	handler := NewHandler(devEnvironment{}, logging.Discard(), configuration, fixedDevServer(upstream.URL))
	polo := httptest.NewServer(http.HandlerFunc(handler.ServeDevServer))
	t.Cleanup(polo.Close)
	return polo
}

func TestServeDevServerInjectsTheConfigurationIntoTheManagerOnly(t *testing.T) {
	polo := newDevProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"raw"`)
		io.WriteString(w, viteManager)
	}))

	req, _ := http.NewRequest(http.MethodGet, polo.URL+"/_polo_/public/manager.html", nil)
	req.Header.Set("If-None-Match", `"raw"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	want := `<script type="module">window.$RefreshReg$ = () => {};</script>` +
		`<script>window.configuration = {"advancedTerminalOutput":true,"integrationsPublicURL":""};</script>`
	if resp.StatusCode != http.StatusOK || string(body) != want {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if resp.Header.Get("ETag") != "" {
		t.Fatalf("the ETag of the raw page went through")
	}

	// Anything else goes through untouched
	resp, err = http.Get(polo.URL + "/_polo_/public/manager/src/index.tsx")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != viteManager {
		t.Fatalf("body = %s", body)
	}
}

func TestServeDevServerWithoutViteAnswers503(t *testing.T) {
	handler := NewHandler(devEnvironment{}, logging.Discard(), &models.RootConfiguration{}, fixedDevServer(""))
	recorder := httptest.NewRecorder()
	handler.ServeDevServer(recorder, httptest.NewRequest(http.MethodGet, "/_polo_/public/manager.html", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", recorder.Code)
	}
}

// The HMR socket of Vite goes through Polo
func TestServeDevServerProxiesTheHMRSocket(t *testing.T) {
	polo := newDevProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Sec-WebSocket-Protocol") != "vite-hmr" {
			http.Error(w, "not a vite-hmr socket", http.StatusBadRequest)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprint(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Protocol: vite-hmr\r\n\r\n")
		rw.Flush()
		line, _ := rw.ReadString('\n')
		fmt.Fprintf(rw, "echo %s", line)
		rw.Flush()
	}))

	conn, err := net.Dial("tcp", strings.TrimPrefix(polo.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "GET /_polo_/public/?token=abc HTTP/1.1\r\nHost: polo.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Protocol: vite-hmr\r\n\r\n")
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	fmt.Fprint(conn, "update\n")
	line, err := reader.ReadString('\n')
	if err != nil || line != "echo update\n" {
		t.Fatalf("got %q, %v", line, err)
	}
}
