package execution

import (
	"reflect"
	"strings"
	"testing"
)

func TestLineWriter(t *testing.T) {
	cases := []struct {
		name   string
		writes []string
		want   []string
	}{
		{"single line", []string{"hello\n"}, []string{"hello"}},
		{"split across writes", []string{"hel", "lo\nwor", "ld\n"}, []string{"hello", "world"}},
		{"crlf", []string{"a\r\nb\r\n"}, []string{"a", "b"}},
		{"empty lines", []string{"\n\nx\n"}, []string{"", "", "x"}},
		{"pending flushed", []string{"no newline"}, []string{"no newline"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := []string{}
			w := NewLineWriter(func(line string) { got = append(got, line) })
			for _, s := range c.writes {
				n, err := w.Write([]byte(s))
				if err != nil || n != len(s) {
					t.Fatalf("Write(%q) = %d, %v", s, n, err)
				}
			}
			w.Flush()
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestLineWriterSplitsVeryLongLines(t *testing.T) {
	got := []int{}
	w := NewLineWriter(func(line string) { got = append(got, len(line)) })
	w.Write([]byte(strings.Repeat("a", maxLineLength*2+10)))
	w.Flush()
	if !reflect.DeepEqual(got, []int{maxLineLength, maxLineLength, 10}) {
		t.Fatalf("got %v", got)
	}
}
