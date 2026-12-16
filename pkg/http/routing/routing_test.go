package routing

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/models/output"
)

func TestInjectHelper(t *testing.T) {
	only := []*regexp.Regexp{regexp.MustCompile(`^/fragment$`)}
	cases := []struct {
		name   string
		page   string
		always bool
		path   string
		want   string
	}{
		{"after the body tag", `<html><body class="x"><p>hi</p></body></html>`, false, "/", `<html><body class="x">[H]<p>hi</p></body></html>`},
		{"first body tag only", `<body><body>`, false, "/", `<body>[H]<body>`},
		{"no body, not forced", `<p>fragment</p>`, false, "/other", `<p>fragment</p>`},
		{"no body, always", `<p>fragment</p>`, true, "/other", `<body>[H]<p>fragment</p></body>`},
		{"no body, matching path", `<p>fragment</p>`, false, "/fragment", `<body>[H]<p>fragment</p></body>`},
	}
	for _, c := range cases {
		if got := injectHelper(c.page, "[H]", c.always, only, c.path); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Regression: escaped backslashes were doubled in the session JSON before it was base64-encoded,
// so a backslash in a commit message came out as two (S5)
func TestRenderHelperEmbedsTheSessionAsJSON(t *testing.T) {
	template := `<div data-pos-x="SESSION_HELPER_X" data-pos-y="SESSION_HELPER_Y" data-activity="SESSION_HELPER_ACTIVITY" data-logs="SESSION_HELPER_LOGS"></div><script>JSON.parse(atob(` + "`%%currentSession%%`" + `))</script>`
	session := output.Session{UUID: "u", CommitMessage: "Fix \"quotes\", C:\\path and ünïcødé\n"}
	helper := renderHelper(template, session, models.Helper{Position: "top-right", Activity: models.HelperActivityExpand}, false)
	if !strings.Contains(helper, `data-pos-x="right" data-pos-y="top" data-activity="expand" data-logs="false"`) {
		t.Fatalf("position, activity or logs not applied: %s", helper)
	}
	// Unset, the helper shows no activity, as before helper.activity
	if unset := renderHelper(template, session, models.Helper{}, true); !strings.Contains(unset, `data-activity="off"`) {
		t.Fatalf("an unset activity is not off: %s", unset)
	}
	encoded := regexp.MustCompile("atob\\(`([^`]*)`\\)").FindStringSubmatch(helper)[1]
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var embedded output.Session
	if err := json.Unmarshal(decoded, &embedded); err != nil {
		t.Fatalf("the embedded session is not valid JSON: %v\n%s", err, decoded)
	}
	if embedded.CommitMessage != session.CommitMessage {
		t.Fatalf("commit message = %q, want %q", embedded.CommitMessage, session.CommitMessage)
	}
}

func TestGunzip(t *testing.T) {
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	writer.Write([]byte("<body>page</body>"))
	writer.Close()
	if got, err := gunzip(buffer.Bytes()); err != nil || string(got) != "<body>page</body>" {
		t.Fatalf("gunzip = %q, %v", got, err)
	}
	if _, err := gunzip([]byte("not gzip")); err == nil {
		t.Fatal("gunzip accepted plain text")
	}
	zipped, length, err := tryZipBody("<body>page</body>")
	if err != nil || length == 0 {
		t.Fatalf("tryZipBody: %v", err)
	}
	data := new(bytes.Buffer)
	data.ReadFrom(zipped)
	if got, _ := gunzip(data.Bytes()); string(got) != "<body>page</body>" {
		t.Fatalf("round trip = %q", got)
	}
}

// Regression: a page the application sent in Brotli (dev.verve.bminds.io: a browser takes br
// first) passed through without the helper, Polo decoding gzip only
func TestPagesAreAskedInAnEncodingPoloReads(t *testing.T) {
	cases := []struct{ accept, want string }{
		{"gzip, deflate, br, zstd", "gzip"},
		{"br;q=1.0, gzip;q=0.8", "gzip"},
		{"br, *", "gzip"},
		{"br, zstd", ""},
		{"gzip;q=0, br", ""},
		{"", ""},
	}
	for _, c := range cases {
		header := http.Header{}
		if c.accept != "" {
			header.Set("Accept-Encoding", c.accept)
		}
		pageEncoding(header)
		if got := header.Get("Accept-Encoding"); got != c.want {
			t.Errorf("Accept-Encoding %q: asked %q, want %q", c.accept, got, c.want)
		}
	}
}

func TestDefaultForwardRules(t *testing.T) {
	conf := &models.ApplicationConfiguration{}
	conf.Target = "http://127.0.0.1:{{port}}"
	conf.Host = "app.local"
	conf.Headers = models.Headers{
		Add:     []models.Header{"X-Added=1"},
		Set:     []models.Header{"X-Set=2"},
		Del:     []string{"X-Deleted"},
		Replace: []models.Header{"X-Replaced=3", "X-Absent=4"},
	}
	rules, err := BuildDefaultForwardRules(conf, models.Variables{"port": "4321"}, logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://polo.local/page?q=1", nil)
	req.Header.Set("X-Deleted", "x")
	req.Header.Set("X-Replaced", "original")
	_, req = rules(httptest.NewRecorder(), req)
	if req.URL.Host != "127.0.0.1:4321" || req.URL.Scheme != "http" || req.URL.Path != "/page" || req.URL.RawQuery != "q=1" {
		t.Fatalf("URL = %s", req.URL)
	}
	if req.Host != "app.local" {
		t.Fatalf("Host = %q", req.Host)
	}
	h := req.Header
	if h.Get("X-Added") != "1" || h.Get("X-Set") != "2" || h.Get("X-Replaced") != "3" || h.Get("X-Deleted") != "" || h.Get("X-Absent") != "" {
		t.Fatalf("headers = %v", h)
	}
	conf.Target = "://broken"
	if _, err := BuildDefaultForwardRules(conf, models.Variables{}, logging.Discard()); err == nil {
		t.Fatal("an invalid target was accepted")
	}
}

func TestForwardRulesRewriteWithCaptures(t *testing.T) {
	conf := &models.ApplicationConfiguration{}
	conf.Target = "http://127.0.0.1:{{port}}"
	pattern := models.CompiledForwardPattern{
		Pattern: regexp.MustCompile(`^/api/(\w+)/(\d+)$`),
		Forward: models.Forward{To: "/v2/$1?id=$2", Host: "api.local", Headers: models.Headers{Add: []models.Header{"X-Forward=yes"}}},
	}
	req := httptest.NewRequest("GET", "http://polo.local/api/users/42", nil)
	rules, err := BuildForwardRules(req, pattern, conf, models.Variables{"port": "1111"}, logging.Discard())
	if err != nil {
		t.Fatal(err)
	}
	_, req = rules(httptest.NewRecorder(), req)
	if req.URL.String() != "http://127.0.0.1:1111/v2/users?id=42" || req.Host != "api.local" || req.Header.Get("X-Forward") != "yes" {
		t.Fatalf("forwarded to %s (host %q, headers %v)", req.URL, req.Host, req.Header)
	}

	// An absolute destination replaces the target
	pattern.Forward = models.Forward{To: "http://other.local:{{port}}/x/$1"}
	req = httptest.NewRequest("GET", "http://polo.local/api/users/42", nil)
	rules, _ = BuildForwardRules(req, pattern, conf, models.Variables{"port": "2222"}, logging.Discard())
	_, req = rules(httptest.NewRecorder(), req)
	if req.URL.String() != "http://other.local:2222/x/users" || req.Host != "other.local:2222" {
		t.Fatalf("absolute forward to %s (host %q)", req.URL, req.Host)
	}
}

func TestTrackingCookies(t *testing.T) {
	recorder := httptest.NewRecorder()
	session := &models.Session{UUID: "1234"}
	TrackSession(recorder, session)
	cookie := (&http.Response{Header: recorder.Header()}).Cookies()[0]
	if cookie.Name != "PoloSession" || cookie.Value != "1234" || cookie.Path != "/" || !cookie.HttpOnly || cookie.MaxAge != 86400 {
		t.Fatalf("tracking cookie = %+v", cookie)
	}
	recorder = httptest.NewRecorder()
	UntrackSession(recorder)
	cookie = (&http.Response{Header: recorder.Header()}).Cookies()[0]
	if cookie.Name != "PoloSession" || cookie.Value != "" || cookie.MaxAge >= 0 {
		t.Fatalf("untracking cookie = %+v", cookie)
	}
}

func TestHostURL(t *testing.T) {
	u, _ := url.Parse("https://example.com:8443/some/path?q=1")
	if got := getHostURL(u).String(); got != "https://example.com:8443" {
		t.Fatalf("getHostURL = %q", got)
	}
}

// What only signed-in people see stays out of shared caches
func TestPrivateCacheControl(t *testing.T) {
	cases := map[string]string{
		"":                                "private",
		"public, max-age=600":             "private, max-age=600",
		"max-age=60, s-maxage=600":        "private, max-age=60",
		"private, max-age=60":             "private, max-age=60",
		"no-store":                        "no-store",
		"no-cache, must-revalidate":       "private, no-cache, must-revalidate",
		"Public,  Max-Age=10 , immutable": "private, Max-Age=10, immutable",
	}
	for in, want := range cases {
		if got := privateCacheControl(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A browser's copy of a page with the helper of now is confirmed by the application (its own
// validator back); with another helper, or none, the page comes whole
func TestPagesWithTheHelperKeepTheirValidators(t *testing.T) {
	for _, app := range []http.Header{{"Etag": {`"abc"`}}, {"Last-Modified": {"Wed, 21 Oct 2026 07:28:00 GMT"}}} {
		etag := helperETag("v1", app)
		asked := http.Header{"If-None-Match": {`W/"other", ` + etag}, "If-Modified-Since": {"Wed, 21 Oct 2026 07:28:00 GMT"}}
		applicationConditions("v1", asked)
		if app.Get("Etag") != "" && (asked.Get("If-None-Match") != `"abc"` || asked.Get("If-Modified-Since") != "") {
			t.Errorf("ETag back: %v", asked)
		}
		if app.Get("Last-Modified") != "" && (asked.Get("If-Modified-Since") != app.Get("Last-Modified") || asked.Get("If-None-Match") != "") {
			t.Errorf("Last-Modified back: %v", asked)
		}
		stale := http.Header{"If-None-Match": {etag}, "If-Modified-Since": {"Wed, 21 Oct 2026 07:28:00 GMT"}}
		applicationConditions("v2", stale)
		if len(stale) != 0 {
			t.Errorf("another helper's copy: %v", stale)
		}
	}
	if helperETag("v1", http.Header{}) != "" {
		t.Error("no validator of the application, no ETag")
	}
}
