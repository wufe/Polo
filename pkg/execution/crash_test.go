package execution

import (
	"fmt"
	"testing"
	"time"
)

// watched feeds lines to a CrashWatch of n lines whose clock reads at(i) for line i, and returns
// what it keeps of them, given their last n as Tail would
func watched(t *testing.T, lines []string, n int, at func(int) time.Time) ([]string, int) {
	t.Helper()
	watch := NewCrashWatch(n)
	line := 0
	watch.now = func() time.Time { return at(line) }
	for i, text := range lines {
		line = i
		watch.Line(text)
	}
	return watch.Kept(lines[max(0, len(lines)-n):], n)
}

func numbered(prefix string, count int) []string {
	lines := make([]string, count)
	for i := range lines {
		lines[i] = fmt.Sprintf("%s %d", prefix, i+1)
	}
	return lines
}

func concat(parts ...[]string) []string {
	var all []string
	for _, part := range parts {
		all = append(all, part...)
	}
	return all
}

var sameTime = func(int) time.Time { return time.Unix(0, 0) }

func TestWithoutACrashTheLastLinesAreKept(t *testing.T) {
	lines := numbered("log", 100)
	kept, crashed := watched(t, lines, 40, sameTime)
	if crashed != -1 || len(kept) != 40 || kept[0] != "log 61" || kept[39] != "log 100" {
		t.Fatalf("kept %v, crash at %d", kept, crashed)
	}
}

func TestACrashAmongTheLastLinesIsFoundThere(t *testing.T) {
	lines := concat(numbered("log", 100), []string{"panic: boom", "", "goroutine 1 [running]:"}, numbered("frame", 10))
	kept, crashed := watched(t, lines, 40, sameTime)
	if len(kept) != 40 || crashed < 0 || kept[crashed] != "panic: boom" || kept[39] != "frame 10" {
		t.Fatalf("kept %v, crash at %d", kept, crashed)
	}
}

func TestTheBeginningOfALongCrashIsKeptWithItsEnd(t *testing.T) {
	lines := concat(numbered("log", 100), []string{"panic: boom", "", "goroutine 1 [running]:"}, numbered("frame", 500))
	kept, crashed := watched(t, lines, 40, sameTime)
	// A quarter before it (10), a quarter from it (10), how many were left out, the last 19
	if len(kept) != 40 || crashed != 10 || kept[9] != "log 100" || kept[10] != "panic: boom" || kept[12] != "goroutine 1 [running]:" {
		t.Fatalf("kept %v, crash at %d", kept, crashed)
	}
	// 603 lines: the 110 first up to the last kept of the crash, the last 19
	if kept[20] != "… 474 lines left out …" || kept[21] != "frame 482" || kept[39] != "frame 500" {
		t.Fatalf("kept %v", kept)
	}
}

func TestACrashPrintingASignalAfterItsReasonIsOneCrash(t *testing.T) {
	// GOTRACEBACK=crash: the fatal error, every goroutine, then SIGABRT and the goroutines again
	lines := concat(numbered("log", 50), []string{"fatal error: concurrent map writes"}, numbered("frame", 200), []string{"SIGABRT: abort", "PC=0x0"}, numbered("register", 100))
	kept, crashed := watched(t, lines, 40, sameTime)
	if crashed < 0 || kept[crashed] != "fatal error: concurrent map writes" {
		t.Fatalf("kept %v, crash at %d", kept, crashed)
	}
}

func TestTheLastCrashCounts(t *testing.T) {
	// A line like the beginning of a crash printed long before the crash
	lines := concat([]string{"panic: not really"}, numbered("log", 100), []string{"panic: boom"}, numbered("frame", 500))
	kept, crashed := watched(t, lines, 40, func(i int) time.Time { return time.Unix(int64(i), 0) })
	if crashed < 0 || kept[crashed] != "panic: boom" {
		t.Fatalf("kept %v, crash at %d", kept, crashed)
	}
}

func TestTooFewLinesToSplitAreTheLast(t *testing.T) {
	if NewCrashWatch(7) != nil {
		t.Fatal("watches within 7 lines")
	}
	var watch *CrashWatch
	watch.Line("panic: boom")
	if kept, crashed := watch.Kept([]string{"a"}, 1); len(kept) != 1 || crashed != -1 {
		t.Fatalf("kept %v, crash at %d", kept, crashed)
	}
}
