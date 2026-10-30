package routing

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
)

func TestTrustedProxies(t *testing.T) {
	cases := []struct {
		entries []string
		remote  string
		want    bool
	}{
		{nil, "127.0.0.1:5000", true},
		{nil, "[::1]:5000", true},
		{nil, "192.168.1.10:5000", true},
		{nil, "172.20.0.3:5000", true},
		{nil, "83.103.105.216:5000", false},
		{[]string{"10.0.0.0/8"}, "127.0.0.1:5000", false},
		{[]string{"10.0.0.0/8"}, "10.1.2.3:5000", true},
		{[]string{"203.0.113.7"}, "203.0.113.7:443", true},
		{[]string{"203.0.113.7"}, "203.0.113.8:443", false},
		{[]string{"private_ranges", "203.0.113.0/24"}, "203.0.113.8:443", true},
		{[]string{"::ffff:127.0.0.1"}, "127.0.0.1:1", true},
		{[]string{}, "127.0.0.1:5000", false},
		{[]string{"not-an-address"}, "127.0.0.1:5000", false},
	}
	for _, c := range cases {
		if got := isTrusted(c.remote, trustedProxies(c.entries, logging.Discard())); got != c.want {
			t.Errorf("trusted_proxies %v, client %s: trusted = %v, want %v", c.entries, c.remote, got, c.want)
		}
	}
}

func TestForwardedHeaders(t *testing.T) {
	loopback := trustedProxies(nil, nil)

	// A trusted proxy (Caddy on this host): its headers reach the session as they are
	r := httptest.NewRequest("GET", "http://ibis.example.com/files", nil)
	r.RemoteAddr = "127.0.0.1:41000"
	r.Header.Set("X-Forwarded-For", "198.51.100.4")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "ibis.example.com")
	setForwardedHeaders(r, loopback)
	if r.Header.Get("X-Forwarded-For") != "198.51.100.4" || r.Header.Get("X-Forwarded-Proto") != "https" || r.Header.Get("X-Forwarded-Host") != "ibis.example.com" {
		t.Fatalf("headers of a trusted proxy changed: %v", r.Header)
	}

	// Anybody else: Polo says what it sees
	r = httptest.NewRequest("GET", "http://ibis.example.com/files", nil)
	r.RemoteAddr = "198.51.100.4:41000"
	r.Header.Set("X-Forwarded-For", "10.0.0.1")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "admin.example.com")
	setForwardedHeaders(r, loopback)
	if _, present := r.Header["X-Forwarded-For"]; present {
		t.Fatalf("X-Forwarded-For of an untrusted client kept: %v", r.Header)
	}
	if r.Header.Get("X-Forwarded-Proto") != "http" || r.Header.Get("X-Forwarded-Host") != "ibis.example.com" {
		t.Fatalf("headers of an untrusted client: %v", r.Header)
	}

	// Missing headers are filled in, TLS included
	r = httptest.NewRequest("GET", "https://polo.example.com:443/", nil)
	r.RemoteAddr = "127.0.0.1:41000"
	r.TLS = &tls.ConnectionState{}
	setForwardedHeaders(r, loopback)
	if r.Header.Get("X-Forwarded-Proto") != "https" || r.Header.Get("X-Forwarded-Host") != "polo.example.com:443" {
		t.Fatalf("headers filled in: %v", r.Header)
	}
}

func TestPreserveHost(t *testing.T) {
	keep := true
	build := func(preserve *bool, host string) *models.ApplicationConfiguration {
		conf := &models.ApplicationConfiguration{}
		conf.Target = "http://127.0.0.1:{{port}}"
		conf.PreserveHost = preserve
		conf.Host = host
		return conf
	}
	variables := models.Variables{"port": "4100"}
	cases := []struct {
		name string
		conf *models.ApplicationConfiguration
		want string
	}{
		{"default: the host of the target", build(nil, ""), "127.0.0.1:4100"},
		{"preserve_host: the host of the client", build(&keep, ""), "ibis.example.com"},
		{"host wins over preserve_host", build(&keep, "app.example.test"), "app.example.test"},
	}
	for _, c := range cases {
		forward, err := BuildDefaultForwardRules(c.conf, variables, logging.Discard())
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "http://ibis.example.com/files", nil)
		_, r = forward(nil, r)
		if r.Host != c.want || r.URL.Host != "127.0.0.1:4100" {
			t.Errorf("%s: Host %q, URL host %q", c.name, r.Host, r.URL.Host)
		}
	}

	// Forwards keep the host of the client too, unless they set one
	conf := build(&keep, "")
	conf.Forwards = []models.Forward{{Pattern: "^/api/(.*)$", To: "/echo?api=$1"}, {Pattern: "^/other/(.*)$", To: "http://127.0.0.1:{{port}}/$1", Host: "other.example.test"}}
	for _, c := range []struct{ path, want string }{{"/api/users", "ibis.example.com"}, {"/other/x", "other.example.test"}} {
		r := httptest.NewRequest("GET", "http://ibis.example.com"+c.path, nil)
		var forward ForwardRules
		for _, pattern := range conf.CompiledForwardPatterns() {
			if pattern.Pattern.MatchString(r.URL.Path) {
				forward, _ = BuildForwardRules(r, pattern, conf, variables, logging.Discard())
			}
		}
		_, r = forward(nil, r)
		if r.Host != c.want {
			t.Errorf("forward %s: Host %q, want %q", c.path, r.Host, c.want)
		}
	}
}

func TestClientAddressTrustsOnlyTheTrustedProxies(t *testing.T) {
	h := &Handler{trusted: trustedProxies(nil, nil)}
	for _, c := range []struct{ remote, forwarded, want string }{
		{"203.0.113.7:1234", "", "203.0.113.7"},
		// Not a proxy: what it says is not read
		{"203.0.113.7:1234", "198.51.100.1", "203.0.113.7"},
		// Caddy on this host
		{"127.0.0.1:5555", "198.51.100.1", "198.51.100.1"},
		// The client wrote an address before its own: the last one not trusted counts
		{"127.0.0.1:5555", "6.6.6.6, 198.51.100.1", "198.51.100.1"},
		{"127.0.0.1:5555", "198.51.100.1, 10.0.0.2", "198.51.100.1"},
		{"127.0.0.1:5555", "", "127.0.0.1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := h.ClientAddress(r); got != c.want {
			t.Errorf("%s with %q: %s, want %s", c.remote, c.forwarded, got, c.want)
		}
	}
}
