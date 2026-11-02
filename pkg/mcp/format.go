package mcp

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/wufe/polo/pkg/models"
)

// The notes are written for the agents as Markdown: one section per application and branch,
// one per note

// listHTML is how much of the HTML of an element list_notes shows (get_note shows it all)
const listHTML = 300

func writeGroup(b *strings.Builder, note *models.Note, head checkoutHead) {
	fmt.Fprintf(b, "\n## %s · %s\n", note.Application, note.Checkout)
	details := []string{}
	if head.remote != "" {
		details = append(details, "Polo's remote: "+head.remote)
	}
	if head.hash != "" {
		details = append(details, fmt.Sprintf("%s is at %s (%s)", note.Checkout, short(head.hash), firstLine(head.message)))
	}
	if len(details) > 0 {
		b.WriteString(strings.Join(details, " · ") + "\n")
	}
}

func (t *tools) writeNote(b *strings.Builder, note *models.Note, head checkoutHead, full bool) {
	state := "open"
	if note.Resolved {
		state = "resolved"
	}
	fmt.Fprintf(b, "\n### Note %d · id %s · %s\n", note.Number, shortID(note.ID), state)
	if full {
		fmt.Fprintf(b, "ID: %s · session %s\n", note.ID, note.Session)
	}
	fmt.Fprintf(b, "Written by %s on %s, %s\n", author(note.Author), when(note.CreatedAt), t.commitRelation(note, head))
	page := "Page: " + inline(note.Page.URL)
	if note.Page.Title != "" {
		page += fmt.Sprintf(" (%q)", note.Page.Title)
	}
	if v := note.Page.Viewport; v.Width > 0 {
		page += fmt.Sprintf(", window %d×%d", v.Width, v.Height)
	}
	b.WriteString(page + "\n")

	e := note.Element
	fmt.Fprintf(b, "Element: %s\n", e.Label)
	if e.Selector != "" {
		fmt.Fprintf(b, "- selector: %s\n", inline(e.Selector))
	}
	if e.Path != "" && e.Path != e.Selector {
		fmt.Fprintf(b, "- path: %s\n", inline(e.Path))
	}
	if len(e.Components) > 0 {
		fmt.Fprintf(b, "- components (innermost first): %s\n", strings.Join(e.Components, " ‹ "))
	}
	if e.Source != "" {
		fmt.Fprintf(b, "- source: %s\n", e.Source)
	}
	if e.Text != "" {
		fmt.Fprintf(b, "- text: %q\n", e.Text)
	}
	if full {
		if len(e.Attributes) > 0 {
			names := make([]string, 0, len(e.Attributes))
			for name := range e.Attributes {
				names = append(names, name)
			}
			sort.Strings(names)
			attributes := make([]string, 0, len(names))
			for _, name := range names {
				attributes = append(attributes, fmt.Sprintf("%s=%q", name, e.Attributes[name]))
			}
			fmt.Fprintf(b, "- attributes: %s\n", strings.Join(attributes, " "))
		}
		if e.Rect.Width > 0 || e.Rect.Height > 0 {
			fmt.Fprintf(b, "- box in the page: x %.0f, y %.0f, %.0f×%.0f\n", e.Rect.X, e.Rect.Y, e.Rect.Width, e.Rect.Height)
		}
		if e.HTML != "" {
			fmt.Fprintf(b, "- HTML:\n\n```html\n%s\n```\n", strings.TrimSpace(e.HTML))
		}
	} else if e.HTML != "" {
		html := strings.Join(strings.Fields(e.HTML), " ")
		if len(html) > listHTML {
			html = html[:listHTML] + "…"
		}
		fmt.Fprintf(b, "- HTML: %s\n", inline(html))
	}

	b.WriteString("\n")
	if note.Text != "" {
		for _, line := range strings.Split(note.Text, "\n") {
			b.WriteString("> " + line + "\n")
		}
	}
	if len(note.Images) > 0 {
		fmt.Fprintf(b, "> %s\n", imagesText(note.Images, full))
	}
	if len(note.Replies) > 0 {
		b.WriteString("\nReplies:\n")
		for _, reply := range note.Replies {
			by := author(reply.Author)
			if reply.Agent {
				by += " (agent)"
			}
			text := strings.ReplaceAll(reply.Text, "\n", "\n  ")
			if len(reply.Images) > 0 {
				text = strings.TrimSpace(text + " " + imagesText(reply.Images, full))
			}
			fmt.Fprintf(b, "- %s, %s: %s\n", by, when(reply.CreatedAt), text)
		}
	}
	if note.Resolved && note.ResolvedAt != nil {
		fmt.Fprintf(b, "\nResolved by %s on %s.\n", author(note.ResolvedBy), when(*note.ResolvedAt))
	}
}

// imagesText tells the images pasted in a note or a reply: get_note sends them after the text,
// in the order they are told
func imagesText(images []models.NoteImage, full bool) string {
	sizes := make([]string, 0, len(images))
	for _, image := range images {
		sizes = append(sizes, fmt.Sprintf("%d×%d", image.Width, image.Height))
	}
	what := fmt.Sprintf("[%d %s pasted: %s", len(images), plural(len(images), "image", "images"), strings.Join(sizes, ", "))
	if full {
		return what + ", attached below]"
	}
	return what + "; get_note shows " + plural(len(images), "it", "them") + "]"
}

// commitRelation tells where the commit of a note is, compared with its checkout now
func (t *tools) commitRelation(note *models.Note, head checkoutHead) string {
	commit := "on commit " + short(note.CommitID)
	if head.hash == "" {
		return commit
	}
	switch behind := t.notes.Behind(note.Application, note.CommitID, head.hash); {
	case behind == 0:
		return commit + ", the head of " + note.Checkout + " now"
	case behind > 0:
		return fmt.Sprintf("%s, %d %s before the head of %s: the code may have changed since", commit, behind, plural(behind, "commit", "commits"), note.Checkout)
	}
	return commit + ", which is not in the history of " + note.Checkout + " now (rebased, or reset?)"
}

func inline(s string) string {
	if s == "" {
		return "/"
	}
	if strings.Contains(s, "`") {
		return "``" + s + "``"
	}
	return "`" + s + "`"
}

func author(name string) string {
	if name == "" {
		return "somebody"
	}
	return name
}

func when(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04 MST")
}

func short(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func firstLine(s string) string {
	return strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
}

func plural(n int, one string, many string) string {
	if n == 1 {
		return one
	}
	return many
}
