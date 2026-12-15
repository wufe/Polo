package execution

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

// crashStart is the first line Go prints when a program crashes, at the start of a line: a
// panic, a fatal error of the runtime, a signal (SIGABRT: abort, SIGSEGV: segmentation violation)
var crashStart = regexp.MustCompile(`^(panic: |fatal error: |SIG[A-Z0-9]+: |unexpected fault address )`)

// crashBurst is how long after the first line of a crash a line like it belongs to the same
// crash: with GOTRACEBACK=crash a Go program prints "fatal error: …", every goroutine, then
// "SIGABRT: abort" and every goroutine again, at once. One printed later starts a crash of its
// own (a program that printed "panic: …" and went on, then crashed)
const crashBurst = 5 * time.Second

// CrashWatch reads the output of a process line by line and remembers where the last crash it
// printed began, with the lines before it: a Go program prints why it crashed first, then the
// stack of every goroutine, thousands of lines for a busy server, which push the reason out of
// its last lines (see Kept). Only its follower uses it: not safe for concurrent use
type CrashWatch struct {
	before, after int
	now           func() time.Time

	// recent are the last lines read (before of them at most), a ring starting at next
	recent []string
	next   int

	count     int       // lines read
	start     int       // the number of the first line of the crash (from 1), 0: none
	at        time.Time // when it was read
	head      []string  // the lines before it, it, and those after it
	fromStart int       // how many of head are the crash's
}

// NewCrashWatch watches for a crash to fit within n lines kept: a quarter of them before its
// first line, a quarter from it, the rest for the end. nil, which watches nothing, for an n too
// small to split
func NewCrashWatch(n int) *CrashWatch {
	if n < 8 {
		return nil
	}
	before := n / 4
	return &CrashWatch{before: before, after: n/2 - before, now: time.Now, recent: make([]string, 0, before)}
}

// Line reads the next line of the output
func (c *CrashWatch) Line(line string) {
	if c == nil {
		return
	}
	c.count++
	line = cutLine(line)
	switch {
	case crashStart.MatchString(line) && (c.start == 0 || c.now().Sub(c.at) > crashBurst):
		c.start, c.at = c.count, c.now()
		c.head = append(c.recentLines(), line)
		c.fromStart = 1
	case c.start != 0 && c.fromStart < c.after:
		c.head = append(c.head, line)
		c.fromStart++
	}
	c.remember(line)
}

func (c *CrashWatch) remember(line string) {
	if len(c.recent) < c.before {
		c.recent = append(c.recent, line)
		return
	}
	c.recent[c.next] = line
	c.next = (c.next + 1) % c.before
}

func (c *CrashWatch) recentLines() []string {
	lines := make([]string, 0, len(c.recent)+c.after)
	lines = append(lines, c.recent[c.next:]...)
	return append(lines, c.recent[:c.next]...)
}

// Kept returns the lines to keep of the output, n at most, given its last n lines (Tail), and
// where its crash begins among them (-1: no crash read). The last lines, when they hold the
// beginning of the crash; else what led to it and its first lines, a line saying how many were
// left out, and the last ones
func (c *CrashWatch) Kept(tail []string, n int) ([]string, int) {
	if c == nil || c.start == 0 {
		return tail, -1
	}
	first := c.head[len(c.head)-c.fromStart]
	if c.count-c.start < len(tail) {
		for i, line := range slices.Backward(tail) {
			if line == first {
				return tail, i
			}
		}
	}
	keep := min(n-len(c.head)-1, len(tail))
	left := c.count - (c.start + c.fromStart - 1) - keep
	if keep < 0 || left <= 0 {
		return tail, -1
	}
	lines := make([]string, 0, len(c.head)+1+keep)
	lines = append(lines, c.head...)
	lines = append(lines, fmt.Sprintf("… %d lines left out …", left))
	lines = append(lines, tail[len(tail)-keep:]...)
	return lines, len(c.head) - c.fromStart
}
