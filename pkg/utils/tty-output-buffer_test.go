package utils

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func readAll(t *testing.T, r io.Reader) []byte {
	t.Helper()
	done := make(chan []byte)
	go func() {
		out, _ := io.ReadAll(r)
		done <- out
	}()
	select {
	case out := <-done:
		return out
	case <-time.After(3 * time.Second):
		t.Fatal("read did not end")
		return nil
	}
}

func TestTTYOutputReadersGetEverythingThenEOF(t *testing.T) {
	output := NewTTYOutput()
	output.Write([]byte("hello "))
	reader := output.GetReadSeeker()
	go func() {
		time.Sleep(50 * time.Millisecond)
		output.Write([]byte("world"))
		output.Close()
	}()
	if got := readAll(t, reader); string(got) != "hello world" {
		t.Fatalf("read %q", got)
	}
}

// Regression: readers polled every 200ms forever and never saw the end (C6)
func TestTTYOutputReaderCloseWakesUpABlockedRead(t *testing.T) {
	output := NewTTYOutput()
	reader := output.GetReadSeeker()
	result := make(chan error)
	go func() {
		_, err := reader.Read(make([]byte, 10))
		result <- err
	}()
	time.Sleep(50 * time.Millisecond)
	reader.Close()
	select {
	case err := <-result:
		if err != io.EOF {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not wake up the read")
	}
}

func TestTTYOutputKeepsTheMostRecentOutput(t *testing.T) {
	output := NewTTYOutput()
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 20; i++ {
		output.Write(chunk)
	}
	output.Write([]byte("end"))
	output.Close()
	got := readAll(t, output.GetReadSeeker())
	if len(got) > maxOutputBufferSize || !bytes.HasSuffix(got, []byte("end")) {
		t.Fatalf("read %d bytes, ending with %q", len(got), got[len(got)-3:])
	}
}

func TestTTYOutputConcurrentWritesAndReads(t *testing.T) {
	output := NewTTYOutput()
	readers := []TTY{output.GetReadSeeker(), output.GetReadSeeker()}
	go func() {
		for i := 0; i < 1000; i++ {
			output.Write([]byte("0123456789"))
		}
		output.Close()
	}()
	for _, r := range readers {
		if got := readAll(t, r); len(got) != 10000 {
			t.Fatalf("read %d bytes", len(got))
		}
	}
}
