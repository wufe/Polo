package logging

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// consoleHandler writes a record per line, for people to read (a terminal, a LaunchAgent
// log file): a short timestamp, the level and the message as it is (neither quoted nor
// escaped), then the attributes as key=value:
//
//	13:47:13 INFO  [ibis 3f6cd9c1] Session available
//
// The first record, and the first of each day, has the date before the time.
// The ANSI escape sequences (colours of the output of the commands) are removed,
// and line breaks are written \n, so that a record stays on one line.
type consoleHandler struct {
	out   *consoleOutput
	level slog.Leveler
	// attrs are the attributes of WithAttrs, formatted already (" key=value")
	attrs string
	// group is the prefix of the keys, from WithGroup ("a.b.")
	group string
}

// consoleOutput is the writer shared by a handler and those derived from it
type consoleOutput struct {
	mutex sync.Mutex
	w     io.Writer
	// day is the date of the last record written
	day string
}

func newConsoleHandler(w io.Writer, level slog.Leveler) *consoleHandler {
	return &consoleHandler{out: &consoleOutput{w: w}, level: level}
}

func (h *consoleHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

func (h *consoleHandler) Handle(_ context.Context, record slog.Record) error {
	line := &bytes.Buffer{}
	h.out.mutex.Lock()
	defer h.out.mutex.Unlock()
	if !record.Time.IsZero() {
		day := record.Time.Format(time.DateOnly)
		if day != h.out.day {
			h.out.day = day
			line.WriteString(day)
			line.WriteByte(' ')
		}
		line.WriteString(record.Time.Format(time.TimeOnly))
		line.WriteByte(' ')
	}
	fmt.Fprintf(line, "%-5s ", levelName(record.Level))
	line.WriteString(Clean(record.Message))
	line.WriteString(h.attrs)
	record.Attrs(func(a slog.Attr) bool {
		appendAttr(line, h.group, a)
		return true
	})
	line.WriteByte('\n')
	_, err := h.out.w.Write(line.Bytes())
	return err
}

func (h *consoleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	formatted := &bytes.Buffer{}
	for _, a := range attrs {
		appendAttr(formatted, h.group, a)
	}
	derived := *h
	derived.attrs += formatted.String()
	return &derived
}

func (h *consoleHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	derived := *h
	derived.group += name + "."
	return &derived
}

// levelName is the name of a level, TRACE for LevelTrace
func levelName(level slog.Level) string {
	if level == LevelTrace {
		return "TRACE"
	}
	return level.String()
}

// appendAttr writes " key=value" (groups as group.key=value), as the slog.Handler contract says:
// empty attributes and empty groups are left out, a group without key is inlined
func appendAttr(line *bytes.Buffer, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, member := range a.Value.Group() {
			appendAttr(line, prefix, member)
		}
		return
	}
	line.WriteByte(' ')
	line.WriteString(prefix + a.Key)
	line.WriteByte('=')
	var value string
	switch a.Value.Kind() {
	case slog.KindTime:
		value = a.Value.Time().Format(time.RFC3339)
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok {
			value = err.Error()
		} else {
			value = a.Value.String()
		}
	default:
		value = a.Value.String()
	}
	value = Clean(value)
	if value == "" || strings.ContainsAny(value, " =\"") {
		value = strconv.Quote(value)
	}
	line.WriteString(value)
}

// ansiSequence matches the ANSI escape sequences: CSI (colours, cursor moves: ESC [ ... letter),
// OSC (titles, links: ESC ] ... BEL or ESC \) and the two-character ones
var ansiSequence = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[ -/]*[0-~])`)

// StripANSI removes the ANSI escape sequences of s (the colours of the output of a command)
func StripANSI(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	return ansiSequence.ReplaceAllString(s, "")
}

// Clean returns s ready to be written on one line of Polo's log: without ANSI escape
// sequences nor trailing line breaks, the line breaks inside written \n (\r for carriage
// returns), the other control characters but tabs written \xNN. Nothing else changes.
func Clean(s string) string {
	s = strings.TrimRight(StripANSI(s), "\r\n")
	clean := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case (r < 0x20 && r != '\t') || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}
