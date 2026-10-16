package rest

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/utils"
)

func ttyServer(t *testing.T, output utils.TTYOutput) (*httptest.Server, chan struct{}) {
	t.Helper()
	finished := make(chan struct{}, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamTTY(w, r, output.GetReadSeeker(), logging.Discard())
		finished <- struct{}{}
	}))
	t.Cleanup(server.Close)
	return server, finished
}

func dial(t *testing.T, server *httptest.Server, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	return websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), header)
}

func waitFinished(t *testing.T, finished chan struct{}) {
	t.Helper()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream handler did not return")
	}
}

func TestStreamTTYSendsOutputAndClosesWhenItEnds(t *testing.T) {
	output := utils.NewTTYOutput()
	output.Write([]byte("hello"))
	server, finished := ttyServer(t, output)

	connection, _, err := dial(t, server, "")
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_, data, err := connection.ReadMessage()
	if err != nil || string(data) != "hello" {
		t.Fatalf("read %q, %v", data, err)
	}
	output.Close()
	if _, _, err := connection.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("expected a normal close, got %v", err)
	}
	waitFinished(t, finished)
}

// Regression: the handler never returned once the browser left, and polled every 200ms
// forever (C6, F1). It returns now, and leaves no goroutine behind.
func TestStreamTTYReturnsWhenTheClientLeaves(t *testing.T) {
	output := utils.NewTTYOutput()
	server, finished := ttyServer(t, output)
	before := runtime.NumGoroutine()

	for i := 0; i < 10; i++ {
		connection, _, err := dial(t, server, "")
		if err != nil {
			t.Fatal(err)
		}
		connection.Close()
		waitFinished(t, finished)
	}

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("%d goroutines before, %d after 10 connections", before, after)
	}
}

// Regression: any origin was accepted, so any web page could read build logs (S2)
func TestStreamTTYRejectsOtherOrigins(t *testing.T) {
	output := utils.NewTTYOutput()
	server, _ := ttyServer(t, output)

	if _, response, err := dial(t, server, "https://evil.example.com"); err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin connection: %v", err)
	}
	connection, _, err := dial(t, server, server.URL)
	if err != nil {
		t.Fatalf("same-origin connection refused: %v", err)
	}
	connection.Close()
}

// Regression: an empty binary frame panicked on dataBuf[0] (S2)
func TestStreamTTYIgnoresEmptyFrames(t *testing.T) {
	output := utils.NewTTYOutput()
	server, finished := ttyServer(t, output)
	connection, _, err := dial(t, server, "")
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	connection.WriteMessage(websocket.BinaryMessage, []byte{})
	connection.WriteMessage(websocket.BinaryMessage, []byte("\x01{\"cols\":80,\"rows\":24}"))
	output.Write([]byte("still alive"))
	_, data, err := connection.ReadMessage()
	if err != nil || string(data) != "still alive" {
		t.Fatalf("read %q, %v", data, err)
	}
	output.Close()
	waitFinished(t, finished)
}
