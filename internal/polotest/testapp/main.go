//go:build !windows

// Command testapp is the application the black-box tests run behind Polo.
//
//	testapp -port 1234 -label main -ppid $PPID
//	testapp -detach -log testapp.log -port 1234 ...   (prints polo[testapp_pid=<pid>] and returns)
//
// It answers:
//
//	/health            200 "ok" (500 with -unhealthy)
//	/echo              JSON describing the request (method, path, query, host, headers)
//	/gzip.html         a gzip-encoded HTML page
//	/negotiated.html   an HTML page in the encoding asked for: br (fake bytes) first, then gzip
//	/plain.txt         a text/plain response
//	/status/<code>     an empty response with that status code
//	/ws                a WebSocket: its first message is the label, then it sends back each message
//	anything else      an HTML page naming the label and the path
//
// With -ppid it exits once that process is gone, so that tests never leave it running.
// With -single <file> it refuses to run next to another instance (the pid in that file).
// With -detach it starts itself in a session of its own, with its output in the -log file,
// and returns: nothing ties it to the shell or the terminal of the command that started it.
package main

import (
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

func main() {
	port := flag.Int("port", 0, "port to listen on, on 127.0.0.1")
	label := flag.String("label", "testapp", "text identifying this instance in its pages")
	ppid := flag.Int("ppid", 0, "exit when this process is gone")
	unhealthy := flag.Bool("unhealthy", false, "answer 500 on /health")
	startDelay := flag.Duration("start-delay", 0, "wait before listening")
	detach := flag.Bool("detach", false, "start in the background, in a session of its own, and print its pid")
	logFile := flag.String("log", "testapp.log", "with -detach, the file receiving the output")
	single := flag.String("single", "", "a file holding the pid of the instance that runs: like an application owning its data, refuse to run next to another one")
	flag.Parse()

	if *detach {
		args := []string{}
		for _, arg := range os.Args[1:] {
			if arg != "-detach" && arg != "--detach" {
				args = append(args, arg)
			}
		}
		output, err := os.OpenFile(*logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			log.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], args...)
		cmd.Stdout = output
		cmd.Stderr = output
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("polo[testapp_pid=%d]\n", cmd.Process.Pid)
		return
	}

	if *ppid > 0 {
		go func() {
			for {
				time.Sleep(300 * time.Millisecond)
				if err := syscall.Kill(*ppid, 0); err != nil {
					log.Printf("exiting: process %d (-ppid) is gone: %v", *ppid, err)
					os.Exit(0)
				}
			}
		}()
	}

	time.Sleep(*startDelay)
	if *single != "" {
		claim(*single)
	}
	log.Printf("testapp %s listening on 127.0.0.1:%d (pid %d, parent %d, -ppid %d)", *label, *port, os.Getpid(), os.Getppid(), *ppid)

	page := func(path string) string {
		return fmt.Sprintf("<!doctype html><html><head><title>%s</title></head><body class=\"app\"><h1>%s</h1><p id=\"path\">%s</p></body></html>", *label, *label, path)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if *unhealthy {
			http.Error(w, "unhealthy", http.StatusInternalServerError)
			return
		}
		w.Write([]byte("ok"))
	})
	echo := func(w http.ResponseWriter, r *http.Request) {
		headers := map[string]string{}
		for k, v := range r.Header {
			headers[k] = strings.Join(v, ",")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Powered-By", "testapp")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"label":   *label,
			"method":  r.Method,
			"path":    r.URL.Path,
			"query":   r.URL.RawQuery,
			"host":    r.Host,
			"headers": headers,
		})
	}
	mux.HandleFunc("/echo", echo)
	mux.HandleFunc("/gzip.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		gz.Write([]byte(page(r.URL.Path)))
	})
	// Like a server that compresses with Brotli whenever the browser takes it (dev.verve.bminds.io):
	// the bytes are not real Brotli, nobody can read them, Polo included
	mux.HandleFunc("/negotiated.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Vary", "Accept-Encoding")
		accept := r.Header.Get("Accept-Encoding")
		switch {
		case strings.Contains(accept, "br"):
			w.Header().Set("Content-Encoding", "br")
			w.Write([]byte("\x1b\x03not really brotli"))
		case strings.Contains(accept, "gzip"):
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			defer gz.Close()
			gz.Write([]byte(page(r.URL.Path)))
		default:
			w.Write([]byte(page(r.URL.Path)))
		}
	})
	mux.HandleFunc("/plain.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("plain " + *label))
	})
	mux.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
		code, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/status/"))
		if err != nil {
			code = http.StatusBadRequest
		}
		w.WriteHeader(code)
	})
	// The origin is not checked: the tests dial without a browser
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		connection, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		if err := connection.WriteMessage(websocket.TextMessage, []byte(*label)); err != nil {
			return
		}
		for {
			kind, message, err := connection.ReadMessage()
			if err != nil {
				return
			}
			if err := connection.WriteMessage(kind, message); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(page(r.URL.Path)))
	})

	// /echo... is answered before the ServeMux, which would clean (redirect) the path:
	// tests check the path exactly as Polo forwarded it
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(strings.ToLower(r.URL.Path), "/echo") {
			echo(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	log.Fatal(http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", *port), handler))
}

// claim writes this pid into file, waiting up to 3 seconds for the instance named there
// (if still alive) to go away; it exits with an error when that one keeps running
func claim(file string) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, _ := os.ReadFile(file)
		other, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || other == os.Getpid() || syscall.Kill(other, 0) != nil {
			break
		}
		if time.Now().After(deadline) {
			log.Fatalf("another instance (pid %d) is running", other)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())), 0644); err != nil {
		log.Fatal(err)
	}
}
