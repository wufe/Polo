//go:build !windows

// Package polotest runs Polo as a black box: the real binary, real git
// repositories and a real application behind it, driven through HTTP only.
//
// The binary under test is built from this checkout, or taken from
// POLO_BINARY: running the same tests against an older build is how the
// interface (configuration in, HTTP out) is kept backward compatible.
package polotest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var (
	buildOnce   sync.Once
	buildDir    string
	poloPath    string
	testappPath string
	buildErr    error
)

// moduleRoot finds the root of the polo module from this file's location
func moduleRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// Binaries returns the paths of the Polo binary under test and of the test application,
// building them once per test process
func Binaries(t testing.TB) (polo string, testapp string) {
	t.Helper()
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "polotest-bin-")
		if buildErr != nil {
			return
		}
		testappPath = filepath.Join(buildDir, "testapp")
		if out, err := goBuild(testappPath, "./internal/polotest/testapp"); err != nil {
			buildErr = fmt.Errorf("building testapp: %v\n%s", err, out)
			return
		}
		if fromEnv := os.Getenv("POLO_BINARY"); fromEnv != "" {
			poloPath, buildErr = filepath.Abs(fromEnv)
			return
		}
		poloPath = filepath.Join(buildDir, "polo")
		if out, err := goBuild(poloPath, "./cmd/server"); err != nil {
			buildErr = fmt.Errorf("building polo: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return poloPath, testappPath
}

func goBuild(output string, pkg string) ([]byte, error) {
	args := []string{"build", "-o", output}
	if os.Getenv("POLOTEST_COVERDIR") != "" && pkg == "./cmd/server" {
		// Coverage of the black box: go tool covdata percent -i=$POLOTEST_COVERDIR
		// The main package must be instrumented too, or nothing gets written
		args = append(args, "-cover", "-coverpkg=./pkg/...,./cmd/server")
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Dir = moduleRoot()
	return cmd.CombinedOutput()
}

// FreePort returns a TCP port free on 127.0.0.1
func FreePort(t testing.TB) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// Instance is a running Polo
type Instance struct {
	t        testing.TB
	URL      string
	Port     int
	Home     string // POLO_CWD: configuration files, database, sessions
	cmd      *exec.Cmd
	binary   string
	log      *bytes.Buffer
	logMutex *sync.Mutex
	stopped  bool
	env      []string
}

// Options configure a Polo instance
type Options struct {
	// Configuration is the content of the configuration file, a Go template-free YAML.
	// The global section gets host, port and sessions folder from the instance:
	// use GlobalConfiguration to build it.
	Configuration string
	// IntegrationsPort, when not zero, is the port of the integrations server
	IntegrationsPort int
}

// GlobalConfiguration returns the "global:" section binding Polo to 127.0.0.1
// (it must never listen on a public interface), plus extra lines (indented by two spaces).
func GlobalConfiguration(port int, home string, extra ...string) string {
	lines := []string{
		"global:",
		"  host: 127.0.0.1",
		fmt.Sprintf("  port: %d", port),
		fmt.Sprintf("  sessions_folder: %s", filepath.Join(home, ".sessions")),
	}
	for _, e := range extra {
		lines = append(lines, "  "+e)
	}
	return strings.Join(lines, "\n") + "\n"
}

// Start runs Polo with the configuration returned by configure, which receives the port
// and the home folder chosen for the instance. It waits until Polo answers.
func Start(t testing.TB, configure func(port int, home string) string) *Instance {
	t.Helper()
	poloBinary, _ := Binaries(t)
	return StartBinary(t, poloBinary, configure)
}

// StartWithEnv is Start with more environment variables (KEY=value) for Polo
func StartWithEnv(t testing.TB, env []string, configure func(port int, home string) string) *Instance {
	t.Helper()
	poloBinary, _ := Binaries(t)
	return startBinary(t, poloBinary, env, configure)
}

// StartBinary is Start with another Polo binary
func StartBinary(t testing.TB, poloBinary string, configure func(port int, home string) string) *Instance {
	t.Helper()
	return startBinary(t, poloBinary, nil, configure)
}

func startBinary(t testing.TB, poloBinary string, env []string, configure func(port int, home string) string) *Instance {
	t.Helper()
	home := t.TempDir()
	port := FreePort(t)

	configuration := configure(port, home)
	if err := os.WriteFile(filepath.Join(home, "polo.yml"), []byte(configuration), 0644); err != nil {
		t.Fatal(err)
	}

	instance := &Instance{
		t:        t,
		URL:      fmt.Sprintf("http://127.0.0.1:%d", port),
		Port:     port,
		Home:     home,
		binary:   poloBinary,
		log:      &bytes.Buffer{},
		logMutex: &sync.Mutex{},
		env:      env,
	}
	t.Cleanup(instance.Stop)
	instance.launch()
	return instance
}

// Restart stops Polo and starts it again, with the same home and configuration.
// With binary, it starts that one instead (an upgrade).
func (p *Instance) Restart(binary ...string) {
	p.t.Helper()
	p.Stop()
	if len(binary) > 0 {
		p.binary = binary[0]
	}
	p.stopped = false
	p.launch()
}

func (p *Instance) launch() {
	t := p.t
	t.Helper()
	instance := p
	home := p.Home
	cmd := exec.Command(p.binary)
	cmd.Dir = home
	cmd.Env = append(append(os.Environ(), "POLO_CWD="+home, "GO_ENV="), p.env...)
	if coverDir := os.Getenv("POLOTEST_COVERDIR"); coverDir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+coverDir)
	}
	writer := &lockedWriter{buffer: instance.log, mutex: instance.logMutex}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	instance.cmd = cmd

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(instance.URL + "/_polo_/api/ping")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("polo did not start:\n%s", instance.Log())
}

type lockedWriter struct {
	buffer *bytes.Buffer
	mutex  *sync.Mutex
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return w.buffer.Write(p)
}

// Log returns what Polo printed so far
func (p *Instance) Log() string {
	p.logMutex.Lock()
	defer p.logMutex.Unlock()
	return p.log.String()
}

// Stop interrupts Polo, then kills it if it does not exit within a few seconds
func (p *Instance) Stop() {
	if p.stopped || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	p.stopped = true
	p.cmd.Process.Signal(syscall.SIGINT)
	done := make(chan struct{})
	go func() {
		p.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		p.cmd.Process.Kill()
		<-done
	}
	if p.t.Failed() || os.Getenv("POLOTEST_LOG") != "" {
		p.t.Logf("polo log:\n%s", p.Log())
	}
}

// Client returns an HTTP client that does not follow redirects and keeps cookies
func (p *Instance) Client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Jar:     jar,
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Response is a response read whole
type Response struct {
	*http.Response
	Body []byte
}

// JSON decodes the body into v, failing the test if it is not JSON
func (r *Response) JSON(t testing.TB, v interface{}) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("%s %s: invalid JSON (%v): %s", r.Request.Method, r.Request.URL, err, r.Body)
	}
}

// Do sends a request to Polo with client (Client() when nil) and reads the response
func (p *Instance) Do(client *http.Client, method string, path string, body interface{}, headers ...string) *Response {
	p.t.Helper()
	if client == nil {
		client = p.Client()
	}
	var reader io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			reader = strings.NewReader(b)
		default:
			encoded, _ := json.Marshal(b)
			reader = bytes.NewReader(encoded)
		}
	}
	req, err := http.NewRequest(method, p.URL+path, reader)
	if err != nil {
		p.t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if strings.EqualFold(headers[i], "Host") {
			req.Host = headers[i+1]
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		p.t.Fatalf("%s %s: %v\n%s", method, path, err, p.Log())
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		p.t.Fatalf("%s %s: reading body: %v", method, path, err)
	}
	return &Response{Response: resp, Body: data}
}

// Get is Do with GET and the default client
func (p *Instance) Get(path string, headers ...string) *Response {
	p.t.Helper()
	return p.Do(nil, http.MethodGet, path, nil, headers...)
}

// Eventually calls condition until it returns true, failing the test after timeout
func Eventually(t testing.TB, timeout time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, what)
}
