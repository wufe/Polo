package utils

import (
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/creack/pty"
	"github.com/google/uuid"
)

// maxOutputBufferSize caps the terminal output kept for a session.
// Readers that fall behind the oldest byte kept continue from there.
const maxOutputBufferSize = 8 << 20

// OutputBuffer keeps the terminal output of a session for its readers.
// Reads block until there is output, the buffer is closed or the reader is closed.
type OutputBuffer struct {
	mutex  sync.Mutex
	cond   *sync.Cond
	data   []byte
	base   int64 // position of data[0] in the whole output
	closed bool
	pty    *os.File
}

func newOutputBuffer() *OutputBuffer {
	b := &OutputBuffer{}
	b.cond = sync.NewCond(&b.mutex)
	return b
}

func (b *OutputBuffer) Write(d []byte) (n int, err error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	b.data = append(b.data, d...)
	if len(b.data) > maxOutputBufferSize {
		// Drop a quarter at once, so that the data gets copied rarely
		drop := len(b.data) - maxOutputBufferSize*3/4
		b.data = append([]byte(nil), b.data[drop:]...)
		b.base += int64(drop)
	}
	b.cond.Broadcast()
	return len(d), nil
}

func (b *OutputBuffer) SetPTY(pty *os.File) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.pty = pty
}

func (b *OutputBuffer) UnsetPTY() {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.pty = nil
}

func (b *OutputBuffer) resize(size TTYSize) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.pty != nil {
		pty.Setsize(b.pty, &pty.Winsize{
			Rows: size.Rows,
			Cols: size.Cols,
			X:    size.X,
			Y:    size.Y,
		})
	}
}

// Close ends the output: readers get io.EOF once they have read everything
func (b *OutputBuffer) Close() error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.closed = true
	b.cond.Broadcast()
	return nil
}

// readAt copies the output from offset into dst, waiting for some if there is none yet.
// It returns the offset to continue from.
func (b *OutputBuffer) readAt(offset int64, dst []byte, readerClosed *bool) (int, int64, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	for {
		if *readerClosed {
			return 0, offset, io.EOF
		}
		if offset < b.base {
			offset = b.base
		}
		if available := b.base + int64(len(b.data)) - offset; available > 0 {
			n := copy(dst, b.data[offset-b.base:])
			return n, offset + int64(n), nil
		}
		if b.closed {
			return 0, offset, io.EOF
		}
		b.cond.Wait()
	}
}

type TTY interface {
	io.ReadSeekCloser
	Resize(size TTYSize)
}

type OutputBufferSeeker struct {
	buf       *OutputBuffer
	offset    int64
	closed    bool // guarded by buf.mutex
	canResize func() bool
	closer    func()
}

func NewOutputBufferSeeker(buf *OutputBuffer, canResize func() bool, closer func()) *OutputBufferSeeker {
	return &OutputBufferSeeker{
		buf:       buf,
		canResize: canResize,
		closer:    closer,
	}
}

func (s *OutputBufferSeeker) Seek(offset int64, whence int) (int64, error) {
	if whence != io.SeekStart {
		return 0, fmt.Errorf("seek whence not supported")
	}

	s.offset = offset
	return offset, nil
}

// Read blocks until there is output to return; it returns io.EOF once the
// buffer or the reader is closed
func (s *OutputBufferSeeker) Read(dst []byte) (n int, err error) {
	n, s.offset, err = s.buf.readAt(s.offset, dst, &s.closed)
	return n, err
}

func (s *OutputBufferSeeker) Resize(size TTYSize) {
	if s.canResize() {
		s.buf.resize(size)
	}
}

// Close releases the reader and wakes up a Read waiting for output
func (s *OutputBufferSeeker) Close() error {
	s.buf.mutex.Lock()
	alreadyClosed := s.closed
	s.closed = true
	s.buf.cond.Broadcast()
	s.buf.mutex.Unlock()
	if !alreadyClosed {
		s.closer()
	}
	return nil
}

var _ TTY = (*OutputBufferSeeker)(nil)

type TTYSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
	X    uint16 `json:"x"`
	Y    uint16 `json:"y"`
}

type TTYOutput interface {
	Write(d []byte) (n int, err error)
	GetReadSeeker() TTY
	// Close ends the output: its readers get io.EOF
	Close() error
}

type ttyOutputImpl struct {
	sync.RWMutex
	buffer  *OutputBuffer
	readers map[string]struct{}
}

func NewTTYOutput() TTYOutput {
	return &ttyOutputImpl{
		buffer:  newOutputBuffer(),
		readers: make(map[string]struct{}),
	}
}

func (o *ttyOutputImpl) Write(d []byte) (n int, err error) {
	return o.buffer.Write(d)
}

func (o *ttyOutputImpl) Close() error {
	return o.buffer.Close()
}

func (o *ttyOutputImpl) GetReadSeeker() TTY {
	id := uuid.NewString()
	o.Lock()
	defer o.Unlock()

	o.readers[id] = struct{}{}
	closeTTY := func() {
		o.Lock()
		defer o.Unlock()
		delete(o.readers, id)
	}
	canResize := func() bool {
		o.RLock()
		defer o.RUnlock()
		return len(o.readers) == 1
	}
	return NewOutputBufferSeeker(o.buffer, canResize, closeTTY)
}
