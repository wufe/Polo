//go:build !windows

package services

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

type devEnvironment struct{ utils.Environment }

func (devEnvironment) IsDev() bool { return true }

type prodEnvironment struct{ utils.Environment }

func (prodEnvironment) IsDev() bool { return false }

func TestDevServerReadsTheAddressOfVite(t *testing.T) {
	server := NewDevServer(devEnvironment{}, logging.Discard())
	// What Vite prints, colors included (even inside the URL)
	output := "\n  \x1b[32m\x1b[1mVITE\x1b[22m v8.3.2\x1b[39m  \x1b[2mready in \x1b[0m\x1b[1m312\x1b[22m\x1b[2m\x1b[0m ms\x1b[22m\n\n" +
		"  \x1b[32m➜\x1b[39m  \x1b[1mLocal\x1b[22m:   \x1b[36mhttp://localhost:\x1b[1m5174\x1b[22m/_polo_/public/\x1b[39m\n"
	server.scan(strings.NewReader(output), true)
	if url := server.URL(); url != "http://127.0.0.1:5174" {
		t.Fatalf("URL() = %q", url)
	}
}

func TestDevServerUsesWDSURL(t *testing.T) {
	t.Setenv("WDS_URL", "http://127.0.0.1:9000/")
	server := NewDevServer(devEnvironment{}, logging.Discard())
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	if url := server.URL(); url != "http://127.0.0.1:9000" {
		t.Fatalf("URL() = %q", url)
	}
	server.Stop()
}

func TestDevServerIsOffInProduction(t *testing.T) {
	t.Setenv("WDS_URL", "http://127.0.0.1:9000")
	server := NewDevServer(prodEnvironment{}, logging.Discard())
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	if url := server.URL(); url != "" {
		t.Fatalf("URL() = %q", url)
	}
}

// Start runs `pnpm exec vite` (here a fake pnpm) and Stop kills it with what it started
func TestDevServerStartsAndStopsVite(t *testing.T) {
	bin := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	fake := "#!/bin/sh\n" +
		"[ \"$1 $2\" = \"exec vite\" ] || exit 2\n" +
		"sleep 60 & echo $! > " + pidFile + "\n" +
		"echo '  ➜  Local:   http://localhost:5999/_polo_/public/'\n" +
		"wait\n"
	if err := os.WriteFile(filepath.Join(bin, "pnpm"), []byte(fake), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WDS_URL", "")

	server := NewDevServer(devEnvironment{}, logging.Discard())
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	if url := server.URL(); url != "http://127.0.0.1:5999" {
		t.Fatalf("URL() = %q", url)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	for _, c := range strings.TrimSpace(string(data)) {
		pid = pid*10 + int(c-'0')
	}

	server.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("a process started by vite (%d) survived Stop", pid)
	}
}
