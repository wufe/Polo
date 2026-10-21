package models

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNoteCleanKeepsTheLimits(t *testing.T) {
	note := &Note{Text: "  \n "}
	if err := note.Clean(); err != ErrEmptyNote {
		t.Fatalf("empty text: %v", err)
	}
	attributes := map[string]string{}
	for i := 0; i < 40; i++ {
		attributes[strings.Repeat("a", i+1)] = "v"
	}
	note = &Note{
		Text: "  Move the totals " + strings.Repeat("é", 3000),
		Element: NoteElement{
			Tag:        "SPAN",
			HTML:       strings.Repeat("<b>ü</b>", 1000),
			Attributes: attributes,
			Components: make([]string, 20),
		},
	}
	if err := note.Clean(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(note.Text, "Move the totals") || len(note.Text) > noteTextLimit || !utf8.ValidString(note.Text) {
		t.Fatalf("text: %d bytes, valid %v", len(note.Text), utf8.ValidString(note.Text))
	}
	e := note.Element
	if e.Tag != "span" || len(e.HTML) > noteHTMLLimit || !utf8.ValidString(e.HTML) || len(e.Attributes) != noteAttributeLimit || len(e.Components) != noteComponentLimit {
		t.Fatalf("element: tag %q, html %d bytes, %d attributes, %d components", e.Tag, len(e.HTML), len(e.Attributes), len(e.Components))
	}
}
