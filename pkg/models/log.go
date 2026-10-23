package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	LogTypeTrace    LogType = "trace"
	LogTypeDebug    LogType = "debug"
	LogTypeInfo     LogType = "info"
	LogTypeWarn     LogType = "warn"
	LogTypeError    LogType = "error"
	LogTypeCritical LogType = "critical"
)

type Log struct {
	When    time.Time `json:"when"`
	UUID    string    `json:"uuid"`
	Type    LogType   `json:"type"`
	Message string    `json:"message"`
	// Application marks the lines of the application running, apart from its build: those of
	// the commands left running it (fire_and_forget), their command line and their output.
	// Only who may read the application's logs gets them (auth.CanReadApplicationLogs)
	Application bool `json:"-"`
}

type LogType string

// WithoutApplicationLogs leaves out the lines of the application running (Log.Application):
// what is left is its build and Polo's own lines
func WithoutApplicationLogs(logs []Log) []Log {
	build := make([]Log, 0, len(logs))
	for _, log := range logs {
		if !log.Application {
			build = append(build, log)
		}
	}
	return build
}

func NewLog(message string, logType LogType) Log {
	return Log{
		When:    time.Now(),
		UUID:    uuid.NewString(),
		Message: message,
		Type:    logType,
	}
}
