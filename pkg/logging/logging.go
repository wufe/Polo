package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/wufe/polo/pkg/utils"
)

type Logger interface {
	Trace(args ...interface{})
	Debug(args ...interface{})
	Print(args ...interface{})
	Info(args ...interface{})
	Warn(args ...interface{})
	Error(args ...interface{})
	Panic(args ...interface{})
	Fatal(args ...interface{})
	Tracef(format string, args ...interface{})
	Debugf(format string, args ...interface{})
	Printf(format string, args ...interface{})
	Infof(format string, args ...interface{})
	Warnf(format string, args ...interface{})
	Errorf(format string, args ...interface{})
	Panicf(format string, args ...interface{})
	Fatalf(format string, args ...interface{})
	Traceln(args ...interface{})
	Debugln(args ...interface{})
	Println(args ...interface{})
	Infoln(args ...interface{})
	Warnln(args ...interface{})
	Errorln(args ...interface{})
	Panicln(args ...interface{})
	Fatalln(args ...interface{})
}

// LevelTrace is below slog.LevelDebug: the diagnostics level (POLO_DIAGNOSTICS=true)
const LevelTrace = slog.Level(-8)

// NewLogger returns Polo's logger: trace, debug and info lines go to stdout,
// warnings and errors to stderr. The level depends on the environment
// (trace with POLO_DIAGNOSTICS=true, debug in development, info otherwise);
// POLO_LOG_FORMAT=json writes JSON lines instead of text.
func NewLogger(environment utils.Environment) Logger {
	level := slog.LevelInfo
	if environment.IsDiagnostics() || environment.IsDebugRace() {
		level = LevelTrace
	} else if environment.IsDev() {
		level = slog.LevelDebug
	}
	json := strings.EqualFold(os.Getenv("POLO_LOG_FORMAT"), "json")
	return &logger{log: slog.New(&splitHandler{
		low:  newHandler(os.Stdout, level, json),
		high: newHandler(os.Stderr, level, json),
	})}
}

// New returns a logger writing text to w from level on (tests use it)
func New(w io.Writer, level slog.Level) Logger {
	return &logger{log: slog.New(newHandler(w, level, false))}
}

// Discard returns a logger writing nothing
func Discard() Logger {
	return New(io.Discard, slog.LevelError+100)
}

func newHandler(w io.Writer, level slog.Level, json bool) slog.Handler {
	options := &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.LevelKey && a.Value.Any() == LevelTrace {
				a.Value = slog.StringValue("TRACE")
			}
			return a
		},
	}
	if json {
		return slog.NewJSONHandler(w, options)
	}
	return slog.NewTextHandler(w, options)
}

// splitHandler sends records below warning to low, the others to high
type splitHandler struct {
	low  slog.Handler
	high slog.Handler
}

func (h *splitHandler) pick(level slog.Level) slog.Handler {
	if level >= slog.LevelWarn {
		return h.high
	}
	return h.low
}

func (h *splitHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.pick(level).Enabled(ctx, level)
}

func (h *splitHandler) Handle(ctx context.Context, record slog.Record) error {
	return h.pick(record.Level).Handle(ctx, record)
}

func (h *splitHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &splitHandler{low: h.low.WithAttrs(attrs), high: h.high.WithAttrs(attrs)}
}

func (h *splitHandler) WithGroup(name string) slog.Handler {
	return &splitHandler{low: h.low.WithGroup(name), high: h.high.WithGroup(name)}
}

// logger implements Logger, the logrus-style interface used throughout Polo, on slog
type logger struct {
	log *slog.Logger
}

func (l *logger) emit(level slog.Level, message string) {
	l.log.Log(context.Background(), level, message)
}

func sprintln(args ...interface{}) string {
	return strings.TrimSuffix(fmt.Sprintln(args...), "\n")
}

func (l *logger) Trace(args ...interface{}) { l.emit(LevelTrace, fmt.Sprint(args...)) }
func (l *logger) Debug(args ...interface{}) { l.emit(slog.LevelDebug, fmt.Sprint(args...)) }
func (l *logger) Print(args ...interface{}) { l.emit(slog.LevelInfo, fmt.Sprint(args...)) }
func (l *logger) Info(args ...interface{})  { l.emit(slog.LevelInfo, fmt.Sprint(args...)) }
func (l *logger) Warn(args ...interface{})  { l.emit(slog.LevelWarn, fmt.Sprint(args...)) }
func (l *logger) Error(args ...interface{}) { l.emit(slog.LevelError, fmt.Sprint(args...)) }
func (l *logger) Panic(args ...interface{}) {
	message := fmt.Sprint(args...)
	l.emit(slog.LevelError, message)
	panic(message)
}
func (l *logger) Fatal(args ...interface{}) {
	l.emit(slog.LevelError, fmt.Sprint(args...))
	os.Exit(1)
}

func (l *logger) Tracef(format string, args ...interface{}) {
	l.emit(LevelTrace, fmt.Sprintf(format, args...))
}
func (l *logger) Debugf(format string, args ...interface{}) {
	l.emit(slog.LevelDebug, fmt.Sprintf(format, args...))
}
func (l *logger) Printf(format string, args ...interface{}) {
	l.emit(slog.LevelInfo, fmt.Sprintf(format, args...))
}
func (l *logger) Infof(format string, args ...interface{}) {
	l.emit(slog.LevelInfo, fmt.Sprintf(format, args...))
}
func (l *logger) Warnf(format string, args ...interface{}) {
	l.emit(slog.LevelWarn, fmt.Sprintf(format, args...))
}
func (l *logger) Errorf(format string, args ...interface{}) {
	l.emit(slog.LevelError, fmt.Sprintf(format, args...))
}
func (l *logger) Panicf(format string, args ...interface{}) {
	message := fmt.Sprintf(format, args...)
	l.emit(slog.LevelError, message)
	panic(message)
}
func (l *logger) Fatalf(format string, args ...interface{}) {
	l.emit(slog.LevelError, fmt.Sprintf(format, args...))
	os.Exit(1)
}

func (l *logger) Traceln(args ...interface{}) { l.emit(LevelTrace, sprintln(args...)) }
func (l *logger) Debugln(args ...interface{}) { l.emit(slog.LevelDebug, sprintln(args...)) }
func (l *logger) Println(args ...interface{}) { l.emit(slog.LevelInfo, sprintln(args...)) }
func (l *logger) Infoln(args ...interface{})  { l.emit(slog.LevelInfo, sprintln(args...)) }
func (l *logger) Warnln(args ...interface{})  { l.emit(slog.LevelWarn, sprintln(args...)) }
func (l *logger) Errorln(args ...interface{}) { l.emit(slog.LevelError, sprintln(args...)) }
func (l *logger) Panicln(args ...interface{}) {
	message := sprintln(args...)
	l.emit(slog.LevelError, message)
	panic(message)
}
func (l *logger) Fatalln(args ...interface{}) {
	l.emit(slog.LevelError, sprintln(args...))
	os.Exit(1)
}
