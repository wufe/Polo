package execution

import "fmt"

// GroupProcess is a process of the group of a command left running (GroupProcesses)
type GroupProcess struct {
	PID int
	// Elapsed is how long it has run, CPU the processor time it used, as ps writes them
	// ([[dd-]hh:]mm:ss, and [hh:]mm:ss.ss)
	Elapsed string
	CPU     string
	Command string
}

func (p GroupProcess) String() string {
	return fmt.Sprintf("pid %d, up %s, cpu %s: %s", p.PID, p.Elapsed, p.CPU, p.Command)
}
