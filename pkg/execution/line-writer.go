package execution

import (
	"bytes"
	"io"
	"sync"
)

// maxLineLength caps the length of a single line: longer lines are split.
// bufio.Scanner, used before, stopped reading at 64 KiB and left the command
// blocked on a full pipe.
const maxLineLength = 1 << 20

// LineWriter is an io.Writer that calls emit once per line written to it.
// The trailing "\n" (and "\r\n") is removed. Safe for concurrent use.
type LineWriter struct {
	mutex   sync.Mutex
	emit    func(string)
	pending []byte
}

func NewLineWriter(emit func(string)) *LineWriter {
	return &LineWriter{emit: emit}
}

func (w *LineWriter) Write(p []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	written := len(p)
	for len(p) > 0 {
		index := bytes.IndexByte(p, '\n')
		if index < 0 {
			w.pending = append(w.pending, p...)
			for len(w.pending) >= maxLineLength {
				w.emitLine(w.pending[:maxLineLength])
				w.pending = append([]byte(nil), w.pending[maxLineLength:]...)
			}
			break
		}
		line := p[:index]
		if len(w.pending) > 0 {
			line = append(w.pending, line...)
			w.pending = nil
		}
		w.emitLine(line)
		p = p[index+1:]
	}
	return written, nil
}

// Flush emits what has been written after the last "\n", if anything
func (w *LineWriter) Flush() {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if len(w.pending) > 0 {
		w.emitLine(w.pending)
		w.pending = nil
	}
}

func (w *LineWriter) emitLine(line []byte) {
	line = bytes.TrimSuffix(line, []byte{'\r'})
	if w.emit != nil {
		w.emit(string(line))
	}
}

var _ io.Writer = (*LineWriter)(nil)
