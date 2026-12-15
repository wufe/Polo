package execution

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Background processes are the commands left running for a session (fire_and_forget).
// Their output goes to a file instead of a pipe: a pipe would kill them (SIGPIPE) when
// Polo exits, and the file can be followed again after Polo restarts.

// StartBackground starts cmd in a process group of its own, appending its output to logPath.
// It returns once the command is started; exited receives the result of its Wait.
func StartBackground(cmd *exec.Cmd, logPath string) (pid int, exited <-chan error, err error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return 0, nil, err
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	setProcessGroup(cmd)
	// Cancelling a context must not reach it: the session stops it
	cmd.Cancel = nil
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return 0, nil, err
	}
	// The child holds its own copy of the file
	logFile.Close()
	result := make(chan error, 1)
	go func() {
		result <- cmd.Wait()
	}()
	return cmd.Process.Pid, result, nil
}

// KillProcessTree stops the process group led by pid: a termination signal first,
// then a kill once grace is over
func KillProcessTree(pid int, grace time.Duration) {
	if pid <= 0 {
		return
	}
	terminateGroup(pid)
	deadline := time.Now().Add(grace)
	for ProcessTreeAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if ProcessTreeAlive(pid) {
		killGroup(pid)
	}
}

// ProcessTreeAlive tells whether a process of the group led by pid is still running
func ProcessTreeAlive(pid int) bool {
	return pid > 0 && groupAlive(pid)
}

// followInterval is how often Follow looks for new output
const followInterval = 200 * time.Millisecond

// Follow passes to onData what gets written to path from offset on, until ctx is done;
// it then reads what is left one last time. It returns the offset it got to.
func Follow(ctx context.Context, path string, offset int64, onData func([]byte)) int64 {
	return FollowRotating(ctx, path, offset, nil, onData)
}

// RotatedPath is where the output of a background process is kept from before the last rotation
// of its file (see FollowRotating)
func RotatedPath(path string) string {
	return path + ".1"
}

// FollowRotating is Follow, starting the file over once it holds rotateAt() bytes (never when
// rotateAt is nil or says 0 or less; asked at each look, so that a change of the configuration
// applies to the processes running). Once everything in the file has been read, what it holds
// goes to RotatedPath (replacing what was there) and the file is truncated where it is: the
// process writing it holds it open in append mode (StartBackground), its next write lands at its
// start. A line written between the last read and the truncation, a few microseconds, is lost:
// see TD-014.
func FollowRotating(ctx context.Context, path string, offset int64, rotateAt func() int64, onData func([]byte)) int64 {
	buffer := make([]byte, 32*1024)
	// read passes on what is new, and tells whether there was any
	read := func() bool {
		file, err := os.Open(path)
		if err != nil {
			return false
		}
		defer file.Close()
		if info, err := file.Stat(); err == nil && info.Size() < offset {
			// Truncated: start over
			offset = 0
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return false
		}
		got := false
		for {
			n, err := file.Read(buffer)
			if n > 0 {
				offset += int64(n)
				got = true
				onData(buffer[:n])
			}
			if err != nil || n == 0 {
				// io.EOF: everything written so far has been read
				return got
			}
		}
	}
	rotate := func() {
		previous := RotatedPath(path)
		partial := previous + ".part"
		if err := copyRange(path, partial, 0, offset, false); err != nil {
			os.Remove(partial)
			return
		}
		// What was written while copying: read, then copied too, until nothing more comes (or
		// the process writes faster than this catches up: the truncation comes after one more read)
		for range 5 {
			from := offset
			if !read() {
				break
			}
			if err := copyRange(path, partial, from, offset, true); err != nil {
				os.Remove(partial)
				return
			}
		}
		if err := os.Truncate(path, 0); err != nil {
			os.Remove(partial)
			return
		}
		offset = 0
		os.Rename(partial, previous)
	}
	ticker := time.NewTicker(followInterval)
	defer ticker.Stop()
	for {
		read()
		if rotateAt != nil {
			if limit := rotateAt(); limit > 0 && offset >= limit {
				rotate()
			}
		}
		select {
		case <-ctx.Done():
			read()
			return offset
		case <-ticker.C:
		}
	}
}

// copyRange copies the bytes of src from offset from to offset to into dst, created again unless
// appending
func copyRange(src string, dst string, from int64, to int64, appending bool) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appending {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	out, err := os.OpenFile(dst, flags, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.NewSectionReader(in, from, to-from)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// maxTailBytes is how much of the end of each file Tail reads at most
const maxTailBytes = 1 << 20

// maxTailLine is the length past which a line kept is cut (a minified bundle printed whole)
const maxTailLine = 4096

// Tail returns the last n lines written into the output file path, oldest first: from the part
// kept before its last rotation too (RotatedPath), when the file holds fewer
func Tail(path string, n int) []string {
	if n <= 0 {
		return nil
	}
	lines := tailOf(path, n)
	if len(lines) < n {
		lines = append(tailOf(RotatedPath(path), n-len(lines)), lines...)
	}
	return lines
}

func tailOf(path string, n int) []string {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	start := max(info.Size()-maxTailBytes, 0)
	data := make([]byte, info.Size()-start)
	if _, err := file.ReadAt(data, start); err != nil && err != io.EOF {
		return nil
	}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if start > 0 && len(lines) > 1 {
		// Its beginning is before what was read
		lines = lines[1:]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, line := range lines {
		lines[i] = cutLine(strings.TrimSuffix(line, "\r"))
	}
	return lines
}

// cutLine cuts a line kept past maxTailLine
func cutLine(line string) string {
	if len(line) > maxTailLine {
		return strings.ToValidUTF8(line[:maxTailLine], "") + "…"
	}
	return line
}
