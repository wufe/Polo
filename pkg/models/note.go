package models

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrEmptyNote = errors.New("a note needs a text or an image")

// Note is a review note left on an element of a session's page (the helper's review mode).
// It belongs to the application and the checkout (branch, tag or commit) the session was
// asked for, and remembers the commit it was written on: when the branch moves on, the note
// stays, and tells how far behind it was written.
type Note struct {
	ID string `json:"id"`
	// Number is the pin of the note, counted per application and checkout
	Number      int    `json:"number"`
	Application string `json:"application"`
	Checkout    string `json:"checkout"`
	CommitID    string `json:"commitID"`
	// Session is the UUID of the session it was written in
	Session string `json:"session"`
	Text    string `json:"text"`
	// Images are the images pasted in the note (the notes written before them have none): their
	// bytes are kept apart, at /_polo_/api/notes/<id>/images/<image id>
	Images    []NoteImage `json:"images,omitempty"`
	Author    string      `json:"author"`
	CreatedAt time.Time   `json:"createdAt"`
	// UpdatedAt is its last change: an open note untouched for a year expires (see the notes service)
	UpdatedAt  time.Time   `json:"updatedAt"`
	Page       NotePage    `json:"page"`
	Element    NoteElement `json:"element"`
	Replies    []NoteReply `json:"replies"`
	Resolved   bool        `json:"resolved"`
	ResolvedAt *time.Time  `json:"resolvedAt,omitempty"`
	ResolvedBy string      `json:"resolvedBy,omitempty"`
}

// NotePage is where the note was written
type NotePage struct {
	// URL is the path, the query and the fragment
	URL      string   `json:"url"`
	Title    string   `json:"title,omitempty"`
	Viewport NoteSize `json:"viewport"`
}

type NoteSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// NoteElement describes the element a note is attached to, the way the helper saw it: enough
// for the helper to find it again, and for a coding agent to find the code that renders it
type NoteElement struct {
	// Label names it for people: button "Save", h2 "Settings", div.card
	Label string `json:"label"`
	// Selector is a CSS selector that matched the element alone
	Selector string `json:"selector"`
	// Path is its ancestry, from the body (or the nearest ancestor with an ID)
	Path       string            `json:"path"`
	Tag        string            `json:"tag"`
	Text       string            `json:"text,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
	// HTML is the beginning of its outer HTML
	HTML string `json:"html,omitempty"`
	// Rect is where it was in the page (scroll included), in CSS pixels
	Rect NoteRect `json:"rect"`
	// Components are the framework components rendering it (React, Vue, Svelte), innermost
	// first, and Source the file the development builds say it comes from
	Components []string `json:"components,omitempty"`
	Source     string   `json:"source,omitempty"`
}

type NoteRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type NoteReply struct {
	Author    string      `json:"author"`
	Text      string      `json:"text"`
	Images    []NoteImage `json:"images,omitempty"`
	CreatedAt time.Time   `json:"createdAt"`
	// Agent is set on the replies written through the MCP server
	Agent bool `json:"agent,omitempty"`
}

// The limits of what a note keeps (longer values are cut)
const (
	noteTextLimit      = 4000
	noteShortLimit     = 300
	noteSelectorLimit  = 1000
	noteHTMLLimit      = 4000
	noteElementText    = 500
	noteURLLimit       = 2000
	noteAttributeLimit = 24
	noteComponentLimit = 12
)

// Clean trims the note's values to their limits; it needs a text or an image
func (n *Note) Clean() error {
	n.Text = cut(strings.TrimSpace(n.Text), noteTextLimit)
	if n.Text == "" && len(n.Images) == 0 {
		return ErrEmptyNote
	}
	n.Page.URL = cut(n.Page.URL, noteURLLimit)
	n.Page.Title = cut(strings.TrimSpace(n.Page.Title), noteShortLimit)
	e := &n.Element
	e.Label = cut(strings.TrimSpace(e.Label), noteShortLimit)
	e.Selector = cut(e.Selector, noteSelectorLimit)
	e.Path = cut(e.Path, noteSelectorLimit)
	e.Tag = cut(strings.ToLower(e.Tag), 64)
	e.Text = cut(strings.TrimSpace(e.Text), noteElementText)
	e.HTML = cut(e.HTML, noteHTMLLimit)
	e.Source = cut(e.Source, noteShortLimit)
	if len(e.Attributes) > 0 {
		attributes := map[string]string{}
		for k, v := range e.Attributes {
			if len(attributes) == noteAttributeLimit {
				break
			}
			if k = cut(strings.TrimSpace(k), 64); k != "" {
				attributes[k] = cut(v, noteShortLimit)
			}
		}
		e.Attributes = attributes
	}
	if len(e.Components) > noteComponentLimit {
		e.Components = e.Components[:noteComponentLimit]
	}
	for i, c := range e.Components {
		e.Components[i] = cut(c, 120)
	}
	return nil
}

// CleanReply trims the text of a reply to its limit; a reply needs a text or an image
func CleanReply(text string, images int) (string, error) {
	text = cut(strings.TrimSpace(text), noteTextLimit)
	if text == "" && images == 0 {
		return "", ErrEmptyNote
	}
	return text, nil
}

// cut shortens s to limit bytes, at a character boundary
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[:limit]
	// Not in the middle of a character
	for i := len(s) - 1; i >= 0 && i >= len(s)-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			if !utf8.FullRuneInString(s[i:]) {
				s = s[:i]
			}
			break
		}
	}
	return s
}
