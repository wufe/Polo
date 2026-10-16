package logging

import (
	"bytes"
	"strings"
	"testing"
)

func TestLoggerLevelsAndFormats(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, LevelTrace)
	l.Tracef("trace %d", 1)
	l.Infoln("info", 2)
	l.Errorf("error %s", "three")
	got := out.String()
	for _, want := range []string{"level=TRACE msg=\"trace 1\"", "level=INFO msg=\"info 2\"", "level=ERROR msg=\"error three\""} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	out.Reset()
	New(&out, LevelTrace+8).Debug("hidden")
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
