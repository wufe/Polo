package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// lines returns the lines written, without their timestamp
func lines(t *testing.T, out *bytes.Buffer) []string {
	t.Helper()
	timestamp := regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} )?\d{2}:\d{2}:\d{2} `)
	result := []string{}
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if line == "" {
			continue
		}
		if !timestamp.MatchString(line) {
			t.Fatalf("no timestamp in %q", line)
		}
		result = append(result, timestamp.ReplaceAllString(line, ""))
	}
	return result
}

func assertLines(t *testing.T, out *bytes.Buffer, want ...string) {
	t.Helper()
	got := lines(t, out)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLoggerLevelsAndFormats(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, LevelTrace)
	l.Tracef("trace %d", 1)
	l.Debug("debug")
	l.Infoln("info", 2)
	l.Warnf("warn")
	l.Errorf("error %s", "three")
	assertLines(t, &out, "TRACE trace 1", "DEBUG debug", "INFO  info 2", "WARN  warn", "ERROR error three")

	out.Reset()
	New(&out, slog.LevelInfo).Debug("hidden")
	if out.Len() != 0 {
		t.Fatalf("a debug line passed an info logger: %s", out.String())
	}
	defer func() {
		if recover() == nil {
			t.Fatal("Panicf did not panic")
		}
	}()
	Discard().Panicf("boom %d", 1)
}

// The message goes as it is: neither quoted nor escaped
func TestConsoleWritesTheMessageAsItIs(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, slog.LevelInfo)
	l.Infof("[%s] %s", "ibis 3f6cd9c1", `Session "main" available	(tab)`)
	l.Infof("ünïcödé ✨ and a \\ backslash")
	assertLines(t, &out, "INFO  [ibis 3f6cd9c1] Session \"main\" available\t(tab)", `INFO  ünïcödé ✨ and a \ backslash`)
}

// The colours of the output of the commands are removed, line breaks keep a record on one line
func TestConsoleStripsANSIAndKeepsOneLinePerRecord(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, LevelTrace)
	l.Debugf("[ibis 3f6cd9c1 stdout] %s", "[ibis] \x1b[90m1:47PM\x1b[0m \x1b[31mERR\x1b[0m \x1b[1mreverse proxy failed\x1b[0m \x1b[36merror=\x1b[0m\x1b[31m\x1b[1m\"context canceled\"\x1b[0m\x1b[0m")
	l.Info("\x1b]0;title\x07\x1b]8;;https://polo.test\x1b\\link\x1b]8;;\x1b\\ \x1b[2K\x1b[1Gdone")
	l.Error("first\nsecond\r\nthird\n")
	l.Info("10%\r20%\x08 bell\x07")
	assertLines(t, &out,
		`DEBUG [ibis 3f6cd9c1 stdout] [ibis] 1:47PM ERR reverse proxy failed error="context canceled"`,
		"INFO  link done",
		`ERROR first\nsecond\r\nthird`,
		`INFO  10%\r20%\x08 bell\x07`,
	)
}

func TestConsoleTimestampHasTheDateOnTheFirstRecordOfEachDay(t *testing.T) {
	var out bytes.Buffer
	handler := newConsoleHandler(&out, slog.LevelInfo)
	day := time.Date(2026, 10, 21, 13, 47, 11, 0, time.Local)
	for _, at := range []time.Time{day, day.Add(2 * time.Second), day.Add(11 * time.Hour), day.Add(11*time.Hour + time.Second)} {
		if err := handler.Handle(context.Background(), slog.NewRecord(at, slog.LevelInfo, "Session available", 0)); err != nil {
			t.Fatal(err)
		}
	}
	// A record without time has none
	handler.Handle(context.Background(), slog.NewRecord(time.Time{}, slog.LevelWarn, "timeless", 0))
	want := "2026-10-21 13:47:11 INFO  Session available\n" +
		"13:47:13 INFO  Session available\n" +
		"2026-10-22 00:47:11 INFO  Session available\n" +
		"00:47:12 INFO  Session available\n" +
		"WARN  timeless\n"
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestConsoleAttributes(t *testing.T) {
	var out bytes.Buffer
	impl := New(&out, slog.LevelInfo).(*logger)
	impl.log.With("session", "3f6cd9c1").WithGroup("request").Info("Proxy error",
		"method", "GET", "path", "/a b", "empty", "", slog.Group("", "inlined", 1), slog.Group("none"),
		"err", os.ErrNotExist, "quote", `say "hi"`, "colour", "\x1b[31mred\x1b[0m")
	assertLines(t, &out, `INFO  Proxy error session=3f6cd9c1 request.method=GET request.path="/a b" request.empty="" `+
		`request.inlined=1 request.err="file does not exist" request.quote="say \"hi\"" request.colour=red`)
}

func TestEnableDebugLowersTheLevelToDebugOnly(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, slog.LevelInfo)
	l.Debug("hidden")
	EnableDebug(l)
	l.Debug("shown")
	l.Trace("hidden too")
	assertLines(t, &out, "DEBUG shown")

	// Diagnostics (trace) stay on
	out.Reset()
	l = New(&out, LevelTrace)
	EnableDebug(l)
	l.Trace("trace")
	assertLines(t, &out, "TRACE trace")
}

func TestJSONStripsANSI(t *testing.T) {
	var out bytes.Buffer
	l := &logger{log: slog.New(newHandler(&out, LevelTrace, true))}
	l.Tracef("[ibis 3f6cd9c1 stdout] %s", "\x1b[31mERR\x1b[0m failed")
	var record map[string]interface{}
	if err := json.Unmarshal(out.Bytes(), &record); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if record["msg"] != "[ibis 3f6cd9c1 stdout] ERR failed" || record["level"] != "TRACE" {
		t.Fatalf("record = %v", record)
	}
}

// What the standard library logs gets Polo's format, as a warning
func TestRedirectStandardLog(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(previous)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	})
	var out bytes.Buffer
	RedirectStandardLog(New(&out, slog.LevelInfo))
	log.Printf("http: TLS handshake error from %s: EOF", "127.0.0.1:1234")
	slog.Info("from a library")
	assertLines(t, &out, "WARN  http: TLS handshake error from 127.0.0.1:1234: EOF", "INFO  from a library")
}

func TestNewStandardLogger(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, slog.LevelDebug)
	NewStandardLogger(l, slog.LevelWarn, "[vite] ").Printf("read error: %s", "EOF")
	NewStandardLogger(l, slog.LevelDebug, "").Println("debug line")
	assertLines(t, &out, "WARN  [vite] read error: EOF", "DEBUG debug line")
}
