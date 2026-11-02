package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

type tools struct {
	notes        *services.NotesService
	applications *storage.Application
	// may tells whether the sender of the request may do that with a note (see register)
	may func(note *models.Note, capability auth.Capability) bool
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func failure(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}, IsError: true}
}

type listArgs struct {
	Application string `json:"application,omitempty" jsonschema:"Only the notes of this application (its name in Polo)"`
	Branch      string `json:"branch,omitempty" jsonschema:"Only the notes of this branch (or tag, or commit) of the applications"`
	Status      string `json:"status,omitempty" jsonschema:"open (the default), resolved, or all"`
}

type noteArgs struct {
	ID string `json:"id" jsonschema:"The ID of the note, as list_notes shows it (its first 8 characters are enough)"`
}

type replyArgs struct {
	ID   string `json:"id" jsonschema:"The ID of the note, as list_notes shows it (its first 8 characters are enough)"`
	Text string `json:"text" jsonschema:"The reply"`
}

type resolveArgs struct {
	ID    string `json:"id" jsonschema:"The ID of the note, as list_notes shows it (its first 8 characters are enough)"`
	Reply string `json:"reply,omitempty" jsonschema:"What changed, and in which commit"`
}

// listSchema is the inferred schema of list_notes, with the values of its status
var listSchema = func() *jsonschema.Schema {
	schema, err := jsonschema.For[listArgs](nil)
	if err != nil {
		panic(err)
	}
	schema.Properties["status"].Enum = []any{"open", "resolved", "all"}
	return schema
}()

// register adds the tools to the server of a request, acting as its sender: what they may with
// the notes of each application is what their role (and their API key) says
func (t *tools) register(server *mcp.Server, r *http.Request) {
	no := false
	signer := agentName(auth.FromRequest(r))
	// The role of this server's credential, for the refusals
	role := string(auth.Anonymous)
	if identity := auth.FromRequest(r); identity != nil {
		role = string(identity.Role)
	}
	refused := func(what string, note *models.Note, capability auth.Capability) *mcp.CallToolResult {
		return failure(fmt.Sprintf("This server's credential (a %s) may not %s the notes of %s: its role or its API key lacks %s.", role, what, note.Application, capability))
	}
	may := func(note *models.Note, capability auth.Capability) bool {
		return auth.Can(r, note.Application, note.Checkout, capability)
	}
	// The tools of this request: may is its sender's
	t = &tools{notes: t.notes, applications: t.applications, may: may}

	mcp.AddTool(server, &mcp.Tool{
		Name:  "list_notes",
		Title: "List review notes",
		Description: "Lists the review notes people left on the pages of the applications Polo serves, the open ones by default, " +
			"grouped by application and branch. Each note says what should change, on which element (label, CSS selector, DOM path, " +
			"text, the beginning of its HTML, its framework components and source file when the page exposes them), on which page, " +
			"and on which commit it was written, compared with the head of its branch now.",
		InputSchema: listSchema,
		Annotations: &mcp.ToolAnnotations{Title: "List review notes", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(_ context.Context, _ *mcp.CallToolRequest, args listArgs) (*mcp.CallToolResult, any, error) {
		return t.listNotes(args.Application, args.Branch, args.Status), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  "get_note",
		Title: "Show a review note",
		Description: "Shows one review note in full: what it asks, the whole HTML excerpt and the attributes of its element, " +
			"where the element was on the page, and the replies, then the images pasted in the note and its replies (screenshots, mockups).",
		Annotations: &mcp.ToolAnnotations{Title: "Show a review note", ReadOnlyHint: true, OpenWorldHint: &no},
	}, func(_ context.Context, _ *mcp.CallToolRequest, args noteArgs) (*mcp.CallToolResult, any, error) {
		return t.getNote(args.ID), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  "reply_to_note",
		Title: "Reply to a review note",
		Description: "Answers a review note: the reply shows under it in Polo's session helper. Use it to ask the reviewer a question, " +
			"or to say why the note was not addressed; resolve_note takes a reply too.",
		Annotations: &mcp.ToolAnnotations{Title: "Reply to a review note", DestructiveHint: &no, OpenWorldHint: &no},
	}, func(_ context.Context, _ *mcp.CallToolRequest, args replyArgs) (*mcp.CallToolResult, any, error) {
		note, err := t.notes.Find(args.ID)
		if err != nil {
			return noteFailure(args.ID, err), nil, nil
		}
		if !may(note, auth.ReplyNotes) {
			return refused("answer", note, auth.ReplyNotes), nil, nil
		}
		note, err = t.notes.Reply(note.ID, signer, args.Text, nil, true)
		if err != nil {
			return noteFailure(args.ID, err), nil, nil
		}
		return text(fmt.Sprintf("Replied to note %d (%s) of %s · %s.", note.Number, shortID(note.ID), note.Application, note.Checkout)), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  "resolve_note",
		Title: "Resolve a review note",
		Description: "Marks a review note as resolved, once its change is committed, with a reply saying what changed and in which " +
			"commit (recommended). The reviewer finds it under Resolved in Polo's session helper, and may open it again.",
		Annotations: &mcp.ToolAnnotations{Title: "Resolve a review note", DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no},
	}, func(_ context.Context, _ *mcp.CallToolRequest, args resolveArgs) (*mcp.CallToolResult, any, error) {
		note, err := t.notes.Find(args.ID)
		if err == nil && !may(note, auth.ResolveNotes) {
			return refused("resolve", note, auth.ResolveNotes), nil, nil
		}
		if err == nil && strings.TrimSpace(args.Reply) != "" && !may(note, auth.ReplyNotes) {
			return failure(fmt.Sprintf("This server's credential may resolve the notes of %s, not answer them: resolve without a reply (it lacks %s).", note.Application, auth.ReplyNotes)), nil, nil
		}
		if err == nil && strings.TrimSpace(args.Reply) != "" {
			note, err = t.notes.Reply(note.ID, signer, args.Reply, nil, true)
		}
		if err == nil {
			note, err = t.notes.SetResolved(note.ID, true, signer)
		}
		if err != nil {
			return noteFailure(args.ID, err), nil, nil
		}
		return text(fmt.Sprintf("Resolved note %d (%s) of %s · %s.", note.Number, shortID(note.ID), note.Application, note.Checkout)), nil, nil
	})
}

func (t *tools) listNotes(application string, branch string, status string) *mcp.CallToolResult {
	switch status {
	case "":
		status = "open"
	case "open", "resolved", "all":
	default:
		return failure(`status is open, resolved or all`)
	}
	if application != "" && t.applications.Get(application) == nil {
		names := []string{}
		for _, a := range t.applications.GetAll() {
			names = append(names, a.GetConfiguration().Name)
		}
		return failure(fmt.Sprintf("Polo has no application named %q (it has: %s).", application, strings.Join(names, ", ")))
	}
	notes, err := t.notes.List(application, "")
	if err != nil {
		return failure("Could not read the notes: " + err.Error())
	}
	selected := []*models.Note{}
	for _, note := range notes {
		// Only the notes the sender may read (read_notes)
		if !t.may(note, auth.ReadNotes) {
			continue
		}
		if (branch == "" || note.Checkout == branch) && (status == "all" || note.Resolved == (status == "resolved")) {
			selected = append(selected, note)
		}
	}
	scope := ""
	if application != "" {
		scope += " of " + application
	}
	if branch != "" {
		scope += " on " + branch
	}
	adjective := status + " "
	if status == "all" {
		adjective = ""
	}
	if len(selected) == 0 {
		return text(fmt.Sprintf("No %snotes%s. People write them in Polo's session helper (Review), on the pages of the sessions.", adjective, scope))
	}
	sort.SliceStable(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if a.Application != b.Application {
			return a.Application < b.Application
		}
		if a.Checkout != b.Checkout {
			return a.Checkout < b.Checkout
		}
		return a.Number < b.Number
	})
	var b strings.Builder
	fmt.Fprintf(&b, "%d %s%s%s.\n", len(selected), adjective, plural(len(selected), "note", "notes"), scope)
	group := ""
	var head checkoutHead
	for _, note := range selected {
		if key := note.Application + "\x00" + note.Checkout; key != group {
			group = key
			head = t.head(note.Application, note.Checkout)
			writeGroup(&b, note, head)
		}
		t.writeNote(&b, note, head, false)
	}
	return text(b.String())
}

func (t *tools) getNote(id string) *mcp.CallToolResult {
	note, err := t.notes.Find(id)
	if err == nil && !t.may(note, auth.ReadNotes) {
		// Not theirs to read: as if there were none
		err = services.ErrNoteNotFound
	}
	if err != nil {
		return noteFailure(id, err)
	}
	var b strings.Builder
	head := t.head(note.Application, note.Checkout)
	writeGroup(&b, note, head)
	t.writeNote(&b, note, head, true)
	result := text(b.String())
	// The images pasted in the note, then in its replies
	images := append([]models.NoteImage{}, note.Images...)
	for _, reply := range note.Replies {
		images = append(images, reply.Images...)
	}
	for _, image := range images {
		kind, data, err := t.notes.Image(note.ID, image.ID)
		if err != nil {
			result.Content = append(result.Content, &mcp.TextContent{Text: fmt.Sprintf("(Image %s is missing: %s)", image.ID, err)})
			continue
		}
		result.Content = append(result.Content, &mcp.ImageContent{Data: data, MIMEType: kind})
	}
	return result
}

// checkoutHead is where the checkout of a note is now
type checkoutHead struct {
	hash    string
	message string
	remote  string
}

func (t *tools) head(application string, checkout string) checkoutHead {
	app := t.applications.Get(application)
	if app == nil {
		return checkoutHead{}
	}
	// What an agent is handed, and keeps in its transcript: never a secret left in the URL
	head := checkoutHead{remote: utils.RedactSecrets(app.GetConfiguration().Remote)}
	app.RLock()
	if branch, ok := app.BranchesMap[checkout]; ok && branch != nil {
		head.hash, head.message = branch.Hash, branch.Message
	} else if tag, ok := app.TagsMap[checkout]; ok && tag != nil {
		head.hash, head.message = tag.Hash, tag.Message
	}
	app.RUnlock()
	return head
}

func noteFailure(id string, err error) *mcp.CallToolResult {
	switch {
	case errors.Is(err, services.ErrNoteNotFound):
		return failure(fmt.Sprintf("There is no note %q: list_notes shows their IDs.", id))
	case errors.Is(err, services.ErrAmbiguousNote):
		return failure(fmt.Sprintf("More than one note starts with %q: give more of its ID.", id))
	case errors.Is(err, models.ErrEmptyNote):
		return failure("The text is empty.")
	}
	return failure(err.Error())
}

// agentName signs what the agents write: the name of the token they use ("agent" without
// global.auth, where nobody signs in); with a person's token, that person's name (see TD-004)
func agentName(identity *auth.Identity) string {
	if identity != nil && identity.Name != "" {
		return identity.Name
	}
	return "agent"
}
