package services

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/wufe/polo/pkg/execution"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

// devServerReadyTimeout bounds how long a request waits for Vite to start
const devServerReadyTimeout = 30 * time.Second

// viteLocalURL matches the line where Vite prints its address ("Local: http://127.0.0.1:5173/_polo_/public/")
var viteLocalURL = regexp.MustCompile(`Local:\s+(https?://[^\s/]+)`)

// ansiSequence matches the colors in the output of Vite
var ansiSequence = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// DevServer is the Vite server of the client in development (GO_ENV=development).
// Polo starts it as a subprocess and proxies /_polo_/public/* to it, the HMR socket
// included; with WDS_URL set, it uses the server running there instead.
// In production the client is embedded in the binary and there is no dev server.
type DevServer struct {
	log      logging.Logger
	enabled  bool
	mutex    sync.Mutex
	url      string
	ready    chan struct{}
	once     sync.Once
	cmd      *exec.Cmd
	exited   chan struct{}
	stopping bool
}

func NewDevServer(environment utils.Environment, logger logging.Logger) *DevServer {
	server := &DevServer{
		log:     logger,
		enabled: environment.IsDev(),
		ready:   make(chan struct{}),
	}
	if external := os.Getenv("WDS_URL"); server.enabled && external != "" {
		server.setURL(strings.TrimSuffix(external, "/"))
	}
	return server
}

func (d *DevServer) setURL(url string) {
	d.mutex.Lock()
	d.url = url
	d.mutex.Unlock()
	d.once.Do(func() { close(d.ready) })
}

// URL returns the address of the dev server, waiting for it to start;
// it is empty when there is none (production, or Vite did not start)
func (d *DevServer) URL() string {
	if !d.enabled {
		return ""
	}
	select {
	case <-d.ready:
	case <-time.After(devServerReadyTimeout):
	}
	d.mutex.Lock()
	defer d.mutex.Unlock()
	return d.url
}

// Start runs Vite (`pnpm exec vite`) from the folder holding vite.config.ts,
// found from the working directory upwards; it returns once Vite is started, not ready.
func (d *DevServer) Start() error {
	if !d.enabled {
		return nil
	}
	select {
	case <-d.ready:
		// WDS_URL: someone else runs it
		return nil
	default:
	}
	folder, err := findViteFolder()
	if err != nil {
		return err
	}
	cmd := exec.Command("pnpm", "exec", "vite")
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0", "BROWSER=none")
	execution.SetProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting vite: %w", err)
	}
	d.log.Infof("[vite] started in %s (pid %d)", folder, cmd.Process.Pid)

	d.mutex.Lock()
	d.cmd = cmd
	d.exited = make(chan struct{})
	d.mutex.Unlock()

	var output sync.WaitGroup
	output.Add(2)
	go func() {
		defer output.Done()
		d.scan(stdout, true)
	}()
	go func() {
		defer output.Done()
		d.scan(stderr, false)
	}()
	go func() {
		output.Wait()
		err := cmd.Wait()
		d.mutex.Lock()
		stopping := d.stopping
		d.mutex.Unlock()
		if !stopping {
			d.log.Errorf("[vite] exited: %v", err)
		}
		close(d.exited)
	}()
	return nil
}

// scan logs the output of Vite and looks for its address
func (d *DevServer) scan(reader io.Reader, stdout bool) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(ansiSequence.ReplaceAllString(scanner.Text(), ""))
		if line == "" {
			continue
		}
		if match := viteLocalURL.FindStringSubmatch(line); match != nil {
			url := strings.Replace(match[1], "localhost", "127.0.0.1", 1)
			d.setURL(url)
			d.log.Infof("[vite] ready on %s", url)
		}
		if stdout {
			d.log.Infof("[vite] %s", line)
		} else {
			d.log.Warnf("[vite] %s", line)
		}
	}
}

// Stop kills Vite (and whatever it started)
func (d *DevServer) Stop() {
	d.mutex.Lock()
	cmd, exited := d.cmd, d.exited
	d.stopping = true
	d.mutex.Unlock()
	if cmd == nil {
		return
	}
	execution.KillProcessGroup(cmd)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		d.log.Warnf("[vite] did not exit")
	}
}

func findViteFolder() (string, error) {
	folder, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(folder, "vite.config.ts")); err == nil {
			return folder, nil
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return "", errors.New("vite.config.ts not found from the working directory up: run Polo from its repository in development, or set WDS_URL")
		}
		folder = parent
	}
}
