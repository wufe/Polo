package models

import (
	"path/filepath"
	"strings"
	"sync"
)

// sessionProgress is where a session is while it starts: its last event (the build, the health
// check…) and the start command it runs. It has a lock of its own: the event bus and the
// commands note it under no lock of the session, and the helper of the session it replaces
// reads it (MapSessionActivity)
type sessionProgress struct {
	sync.Mutex
	event   SessionEventType
	step    int
	steps   int
	command string
}

func (p *sessionProgress) reset() {
	p.Lock()
	defer p.Unlock()
	p.event, p.step, p.steps, p.command = "", 0, 0, ""
}

// noteEvent keeps the last event of the session (its event bus calls it)
func (session *Session) noteEvent(eventType SessionEventType) {
	if p := session.progress; p != nil {
		p.Lock()
		p.event = eventType
		p.Unlock()
	}
}

// NoteStep notes the start command the session runs: the step-th of steps. Only its program
// is kept (build.sh of tools/dev/build.sh --release): its arguments may say more than the
// helper should
func (session *Session) NoteStep(step int, steps int, command string) {
	if p := session.progress; p != nil {
		p.Lock()
		p.step, p.steps, p.command = step, steps, commandProgram(command)
		p.Unlock()
	}
}

// Progress is the last event of the session, and the start command it runs (the step-th of steps)
func (session *Session) Progress() (event SessionEventType, step int, steps int, command string) {
	p := session.progress
	if p == nil {
		return "", 0, 0, ""
	}
	p.Lock()
	defer p.Unlock()
	return p.event, p.step, p.steps, p.command
}

// commandProgram is the name of the program a command runs: its first word, without its folder
// (variables set before it, FOO=1 make, are skipped)
func commandProgram(command string) string {
	for _, word := range strings.Fields(command) {
		if strings.Contains(word, "=") && !strings.HasPrefix(word, "=") {
			continue
		}
		return filepath.Base(word)
	}
	return ""
}
