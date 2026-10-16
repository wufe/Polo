package background

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

func TestIntervalFromSeconds(t *testing.T) {
	cases := map[float32]time.Duration{
		30:   30 * time.Second,
		1.5:  1500 * time.Millisecond, // Regression: truncated to 1s (K3)
		0.5:  500 * time.Millisecond,  // Regression: truncated to 0, a busy loop (K3)
		0:    minProbeInterval,
		0.01: minProbeInterval,
	}
	for seconds, want := range cases {
		if got := intervalFromSeconds(seconds); got != want {
			t.Errorf("intervalFromSeconds(%v) = %v, want %v", seconds, got, want)
		}
	}
}

// Regression: probe bodies were never closed, leaking a connection per probe (K7)
func TestProbeReusesConnections(t *testing.T) {
	var connections int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", 4096)))
	}))
	server.Config.ConnState = func(c net.Conn, state http.ConnState) {
		if state == http.StateNew {
			atomic.AddInt32(&connections, 1)
		}
	}
	server.Start()
	defer server.Close()

	conf := models.RequestConfiguration{Method: "GET", URL: "/", Status: 200, Timeout: 5}
	for i := 0; i < 20; i++ {
		healthy, err := probe(conf, server.URL, models.Headers{}, "")
		if !healthy || err != nil {
			t.Fatalf("probe %d: %v, %v", i, healthy, err)
		}
	}
	if n := atomic.LoadInt32(&connections); n > 2 {
		t.Fatalf("20 sequential probes opened %d connections", n)
	}
}

func TestProbeReportsUnexpectedStatusAndBadRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Polo") != "yes" || r.Host != "app.local" {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(503)
	}))
	defer server.Close()

	conf := models.RequestConfiguration{Method: "GET", Status: 200, Timeout: 5}
	headers := models.Headers{Set: []models.Header{"X-Polo=yes"}}
	healthy, err := probe(conf, server.URL, headers, "app.local")
	if healthy || err == nil || !strings.Contains(err.Error(), "received status code 503") {
		t.Fatalf("probe = %v, %v", healthy, err)
	}

	// Regression: an invalid request left req nil and panicked (K6)
	conf.Method = "BAD METHOD"
	if healthy, err := probe(conf, server.URL, headers, ""); healthy || err == nil {
		t.Fatalf("probe with an invalid method = %v, %v", healthy, err)
	}
}

func TestProbeTimesOut(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	conf := models.RequestConfiguration{Method: "GET", Status: 200, Timeout: 1}
	start := time.Now()
	if healthy, _ := probe(conf, server.URL, models.Headers{}, ""); healthy {
		t.Fatal("expected a failure")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("probe took %s with a 1s timeout", elapsed)
	}
}

// Regression: a panic while accepting a build was recovered into a local variable
// and the caller received nil (K2)
func TestAcceptSessionBuildReturnsAFailureWhenItPanics(t *testing.T) {
	mutexBuilder := func() utils.RWLocker { return &sync.RWMutex{} }
	logger := logging.Discard()
	conf := models.BuildApplicationConfiguration("app").
		WithRemote("https://example.com/repo.git").
		WithStartCommand("true").
		WithStopCommand("true")
	application, err := models.NewApplicationBuilder(mutexBuilder, logger).Build(conf, "app.yml")
	if err != nil {
		t.Fatal(err)
	}
	// No session storage: the first lookup panics
	worker := &SessionBuildWorker{
		global: &models.GlobalConfiguration{MaxConcurrentSessions: 10},
		log:    logger,
	}
	result := worker.acceptSessionBuild(&queues.SessionBuildInput{Checkout: "main", Application: application})
	if result == nil || result.Result != queues.SessionBuildResultFailed || !strings.Contains(result.FailingReason, "uncaught error") {
		t.Fatalf("result = %+v", result)
	}
}
