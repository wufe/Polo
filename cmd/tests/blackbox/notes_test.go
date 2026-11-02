//go:build !windows

package blackbox

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

const watchedMain = "fetch:\n  interval: 1\nbranches:\n  - test: ^main$\n    main: true\n    watch: true"

// startedSession waits for the session of checkout on commit (any commit when empty) to start
func (e *env) startedSession(checkout string, commit string) object {
	e.t.Helper()
	var session object
	polotest.Eventually(e.t, 90*time.Second, "a started session of "+checkout, func() bool {
		for _, s := range e.aliveSessions() {
			if s["checkout"] == checkout && s["status"] == "started" && (commit == "" || s["commitID"] == commit) {
				session = s
				return true
			}
		}
		return false
	})
	return session
}

// sessionNotes returns the result of GET /_polo_/api/session/<uuid>/notes
func (e *env) sessionNotes(uuid string, headers ...string) (notes []object, canWrite bool) {
	e.t.Helper()
	r := e.polo.Get("/_polo_/api/session/"+uuid+"/notes", append(e.auth, headers...)...)
	if r.StatusCode != http.StatusOK {
		e.t.Fatalf("GET notes of %s = %d: %s", uuid, r.StatusCode, r.Body)
	}
	res := asObject(e.t, result(e.t, r))
	for _, n := range asArray(e.t, res["notes"]) {
		notes = append(notes, asObject(e.t, n))
	}
	return notes, res["canWrite"] == true
}

func noteInput(text string, label string) object {
	return object{
		"text": text,
		"page": object{"url": "/folders?sort=size", "title": "Files", "viewport": object{"width": 1300, "height": 700}},
		"element": object{
			"label": label, "selector": "main > section.table span.meta", "path": "body > div#root > main > section.table > div.head > span.meta",
			"tag": "SPAN", "text": "12 folders · 3.1 TiB", "attributes": object{"class": "meta"}, "html": `<span class="meta">12 folders · 3.1 TiB</span>`,
			"rect": object{"x": 520, "y": 140, "width": 180, "height": 18}, "components": []string{"FolderTotals", "FolderTable"}, "source": "src/folder-table.tsx:42",
		},
	}
}

// The helper writes notes on the checkout of a session, on its commit: when the branch
// moves on, the new session has them too, and they tell how far behind they were written.
// They live in the database (a restart keeps them).
func TestReviewNotesFollowTheBranch(t *testing.T) {
	t.Parallel()
	fixedSince(t, "review notes are new in v2")
	e := startEnv(t, envOptions{apps: func(remote string) []polotest.App {
		// The test application outlives Polo's restart (it follows the test process)
		return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: watchedMain, TestappFlags: fmt.Sprintf("-ppid %d", os.Getpid())}}
	}})
	first := e.startedSession("main", "")
	uuid := first["uuid"].(string)
	if notes, canWrite := e.sessionNotes(uuid); len(notes) != 0 || !canWrite {
		t.Fatalf("notes of a new session: %v, canWrite %v", notes, canWrite)
	}

	add := func(input object) *polotest.Response {
		return e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/"+uuid+"/notes", input, e.auth...)
	}
	r := add(noteInput("  Move the totals below the table  ", `span "12 folders · 3.1 TiB"`))
	if r.StatusCode != http.StatusOK {
		t.Fatalf("POST note = %d: %s", r.StatusCode, r.Body)
	}
	note := asObject(t, result(t, r))
	if note["number"] != 1.0 || note["text"] != "Move the totals below the table" || note["commitID"] != first["commitID"] ||
		note["checkout"] != "main" || note["application"] != "app" || note["session"] != uuid || note["resolved"] != false {
		t.Fatalf("note = %v", note)
	}
	if e := asObject(t, note["element"]); e["tag"] != "span" || e["selector"] != "main > section.table span.meta" || e["source"] != "src/folder-table.tsx:42" {
		t.Fatalf("element = %v", e)
	}
	id := note["id"].(string)
	second := asObject(t, result(t, add(noteInput("Bar looks empty", `span "60.3 KiB"`))))
	if second["number"] != 2.0 {
		t.Fatalf("second note = %v", second)
	}
	if r := add(noteInput("   ", "x")); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty note: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/00000000-0000-0000-0000-000000000000/notes", noteInput("x", "x"), e.auth...); r.StatusCode != http.StatusNotFound {
		t.Fatalf("note on an unknown session: %d", r.StatusCode)
	}

	// Replies, resolution
	r = e.polo.Do(nil, http.MethodPost, "/_polo_/api/notes/"+id+"/replies", object{"text": "Or on hover only"}, e.auth...)
	if replies := asArray(t, asObject(t, result(t, r))["replies"]); r.StatusCode != http.StatusOK || len(replies) != 1 || asObject(t, replies[0])["text"] != "Or on hover only" {
		t.Fatalf("reply: %d %s", r.StatusCode, r.Body)
	}
	r = e.polo.Do(nil, http.MethodPatch, "/_polo_/api/notes/"+id, object{"resolved": true}, e.auth...)
	if resolved := asObject(t, result(t, r)); resolved["resolved"] != true || resolved["resolvedAt"] == nil {
		t.Fatalf("resolve: %d %s", r.StatusCode, r.Body)
	}
	if r := e.polo.Do(nil, http.MethodPatch, "/_polo_/api/notes/"+id, object{}, e.auth...); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("PATCH without resolved: %d", r.StatusCode)
	}
	if notes, _ := e.sessionNotes(uuid); len(notes) != 2 || notes[0]["behind"] != 0.0 || notes[0]["resolved"] != true {
		t.Fatalf("notes = %v", notes)
	}

	// A new commit replaces the session: the notes are behind it now
	commit := e.repo.Commit("main", "Totals below the table", map[string]string{"totals.txt": "below"})
	next := e.startedSession("main", commit)
	notes, _ := e.sessionNotes(next["uuid"].(string))
	if len(notes) != 2 || notes[0]["behind"] != 1.0 || notes[1]["behind"] != 1.0 || notes[0]["commitID"] != first["commitID"] {
		t.Fatalf("notes seen from the new commit: %v", notes)
	}

	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/notes/"+second["id"].(string), nil, e.auth...); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE note = %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/notes/"+second["id"].(string), nil, e.auth...); r.StatusCode != http.StatusNotFound {
		t.Fatalf("DELETE a deleted note = %d", r.StatusCode)
	}

	e.polo.Restart()
	e.waitForApp("app")
	after := e.startedSession("main", commit)
	if notes, _ := e.sessionNotes(after["uuid"].(string)); len(notes) != 1 || notes[0]["id"] != id || len(asArray(t, notes[0]["replies"])) != 1 {
		t.Fatalf("notes after a restart: %v", notes)
	}
}

// Notes go to a coding agent: visitors (even with use, watch and helper) never read nor write
// them, viewers read them, builders write them
func TestReviewNotesNeedASignIn(t *testing.T) {
	t.Parallel()
	fixedSince(t, "review notes are new in v2")
	e := authEnv(t, "  roles:", "    anonymous: [use, watch, helper]")
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	path := "/_polo_/api/session/" + uuid + "/notes"

	if r := e.polo.Get(path); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor reading notes: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, path, noteInput("hi", "x")); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor writing a note: %d", r.StatusCode)
	}
	viewer := []string{"Authorization", "Bearer " + viewerToken}
	if r := e.polo.Do(nil, http.MethodPost, path, noteInput("hi", "x"), viewer...); r.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer writing a note: %d", r.StatusCode)
	}
	note := asObject(t, result(t, e.polo.Do(nil, http.MethodPost, path, noteInput("hi", "x"), e.auth...)))
	if note["author"] != "ci" {
		t.Fatalf("author = %v", note["author"])
	}
	if notes, canWrite := e.sessionNotes(uuid, viewer...); len(notes) != 1 || canWrite {
		t.Fatalf("viewer: %d notes, canWrite %v", len(notes), canWrite)
	}
	for _, r := range []*polotest.Response{
		e.polo.Do(nil, http.MethodPost, "/_polo_/api/notes/"+note["id"].(string)+"/replies", object{"text": "x"}, viewer...),
		e.polo.Do(nil, http.MethodPatch, "/_polo_/api/notes/"+note["id"].(string), object{"resolved": true}, viewer...),
		e.polo.Do(nil, http.MethodDelete, "/_polo_/api/notes/"+note["id"].(string), nil, viewer...),
	} {
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("viewer %s %s: %d", r.Request.Method, r.Request.URL.Path, r.StatusCode)
		}
	}

	// Its images: who may read the notes sees them, nobody else
	pictured := noteInput("", "x")
	pictured["images"] = []object{{"data": pngOf(t, 8, 8)}}
	image := asObject(t, result(t, e.polo.Do(nil, http.MethodPost, path, pictured, e.auth...)))
	url := "/_polo_/api/notes/" + image["id"].(string) + "/images/" + asObject(t, asArray(t, image["images"])[0])["id"].(string)
	if r := e.polo.Get(url); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("visitor seeing an image: %d", r.StatusCode)
	}
	if r := e.polo.Get(url, viewer...); r.StatusCode != http.StatusOK || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("viewer seeing an image: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
}

func pngOf(t *testing.T, width int, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A note or a reply may hold pasted images (the text is optional then): Polo checks what they
// are, keeps them with the note, and shows them to who may read its notes, visitors and coding
// agents included
func TestReviewNotesKeepPastedImages(t *testing.T) {
	t.Parallel()
	fixedSince(t, "images in review notes are new in v2")
	e := authEnv(t, "  roles:", "    anonymous: [use, read_notes]", "mcp:", "  enabled: true")
	uuid := e.createSession("main", "app")["uuid"].(string)
	e.waitForStatus(uuid, "started")
	path := "/_polo_/api/session/" + uuid + "/notes"
	screenshot := pngOf(t, 64, 32)

	input := noteInput("", "x")
	input["images"] = []object{{"data": []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)}}
	if r := e.polo.Do(nil, http.MethodPost, path, input, e.auth...); r.StatusCode != http.StatusBadRequest || !strings.Contains(string(r.Body), "invalid_image") {
		t.Fatalf("an SVG: %d %s", r.StatusCode, r.Body)
	}
	input["images"] = []object{{"data": screenshot}}
	note := asObject(t, result(t, e.polo.Do(nil, http.MethodPost, path, input, e.auth...)))
	images := asArray(t, note["images"])
	if note["text"] != "" || len(images) != 1 {
		t.Fatalf("a note of an image: %v", note)
	}
	pasted := asObject(t, images[0])
	if pasted["type"] != "image/png" || pasted["width"] != 64.0 || pasted["height"] != 32.0 || pasted["size"] != float64(len(screenshot)) {
		t.Fatalf("the image = %v", pasted)
	}
	id := note["id"].(string)
	r := e.polo.Get("/_polo_/api/notes/" + id + "/images/" + pasted["id"].(string))
	if r.StatusCode != http.StatusOK || r.Header.Get("Content-Type") != "image/png" || r.Header.Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(r.Body, screenshot) {
		t.Fatalf("a visitor who reads the notes, seeing the image: %d %v", r.StatusCode, r.Header)
	}
	if r := e.polo.Get("/_polo_/api/notes/" + id + "/images/0d6c6d4e-0000-4000-8000-000000000000"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("an image the note does not have: %d", r.StatusCode)
	}

	answered := asObject(t, result(t, e.polo.Do(nil, http.MethodPost, "/_polo_/api/notes/"+id+"/replies",
		object{"text": "Like this", "images": []object{{"data": pngOf(t, 16, 16)}}}, e.auth...)))
	if replies := asArray(t, answered["replies"]); len(replies) != 1 || len(asArray(t, asObject(t, replies[0])["images"])) != 1 {
		t.Fatalf("a reply with an image: %v", answered["replies"])
	}

	// A coding agent gets the images after the text
	answer := e.mcpCall("tools/call", object{"name": "get_note", "arguments": object{"id": id}}, e.auth...)
	content := asArray(t, asObject(t, answer["result"])["content"])
	if len(content) != 3 || !strings.Contains(asObject(t, content[0])["text"].(string), "[1 image pasted: 64×32, attached below]") {
		t.Fatalf("get_note: %v", content)
	}
	if first := asObject(t, content[1]); first["type"] != "image" || first["mimeType"] != "image/png" || first["data"] != base64.StdEncoding.EncodeToString(screenshot) {
		t.Fatalf("the image of get_note: %v", first["type"])
	}
}

// mcpCall sends one JSON-RPC message to the MCP server and decodes the answer (nil for 202)
func (e *env) mcpCall(method string, params interface{}, headers ...string) object {
	e.t.Helper()
	message := object{"jsonrpc": "2.0", "id": 7, "method": method}
	if params != nil {
		message["params"] = params
	}
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", message, append([]string{"Content-Type", "application/json", "Accept", "application/json, text/event-stream"}, headers...)...)
	if r.StatusCode != http.StatusOK {
		e.t.Fatalf("MCP %s = %d: %s", method, r.StatusCode, r.Body)
	}
	var answer object
	if err := json.Unmarshal(r.Body, &answer); err != nil {
		e.t.Fatalf("MCP %s: %v: %s", method, err, r.Body)
	}
	if answer["id"] != 7.0 || answer["jsonrpc"] != "2.0" {
		e.t.Fatalf("MCP %s answer: %s", method, r.Body)
	}
	return answer
}

// toolText calls a tool and returns the text of its result
func (e *env) toolText(name string, arguments object, headers ...string) (string, bool) {
	e.t.Helper()
	answer := e.mcpCall("tools/call", object{"name": name, "arguments": arguments}, headers...)
	if answer["error"] != nil {
		e.t.Fatalf("tool %s: %v", name, answer["error"])
	}
	res := asObject(e.t, answer["result"])
	content := asArray(e.t, res["content"])
	if len(content) != 1 || asObject(e.t, content[0])["type"] != "text" {
		e.t.Fatalf("tool %s content: %v", name, content)
	}
	return asObject(e.t, content[0])["text"].(string), res["isError"] == true
}

func TestMCPServerIsOffByDefault(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the MCP server is new in v2")
	e := startEnv(t, envOptions{})
	// The path goes to the default application, like any path Polo does not serve
	r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", object{"jsonrpc": "2.0", "id": 1, "method": "initialize"}, "Content-Type", "application/json")
	if strings.Contains(string(r.Body), "protocolVersion") {
		t.Fatalf("MCP server answered while off: %d %s", r.StatusCode, r.Body)
	}
}

// Without a sign-in, only localhost reaches the server (DNS rebinding); with one, a proxy in
// front of Polo (on the same host) does too: the token protects it
func TestMCPServerHostsWithAndWithoutSignIn(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the MCP server is new in v2")
	initialize := object{"protocolVersion": "2025-06-18", "capabilities": object{}, "clientInfo": object{"name": "test", "version": "1"}}
	post := func(e *env, host string) int {
		message := object{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": initialize}
		headers := append([]string{"Content-Type", "application/json", "Accept", "application/json, text/event-stream", "Host", host}, e.auth...)
		return e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", message, headers...).StatusCode
	}
	open := startEnv(t, envOptions{globalExtra: []string{"mcp:", "  enabled: true"}})
	if status := post(open, "localhost"); status != http.StatusOK {
		t.Fatalf("without a sign-in, from localhost: %d", status)
	}
	if status := post(open, "polo.example.test"); status != http.StatusForbidden {
		t.Fatalf("without a sign-in, through a proxy: %d", status)
	}
	signed := authEnv(t, "mcp:", "  enabled: true")
	if status := post(signed, "polo.example.test"); status != http.StatusOK {
		t.Fatalf("with a sign-in, through a proxy: %d", status)
	}
}

// A coding agent reads the notes through the MCP server (global.mcp), with Polo's tokens,
// and resolves them once committed
func TestMCPServerServesTheNotes(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the MCP server is new in v2")
	e := startEnv(t, envOptions{
		auth: []string{"Authorization", "Bearer " + builderToken},
		globalExtra: []string{
			"mcp:", "  enabled: true",
			"auth:", "  cookie_secret: test-cookie-secret-0123456789abcdef", "  tokens:",
			"    - name: claude", "      token: " + builderToken,
			"    - name: guest", "      token: " + viewerToken, "      role: viewer",
		},
		apps: func(remote string) []polotest.App {
			return []polotest.App{{Name: "app", Remote: remote, IsDefault: true, Extra: watchedMain}}
		},
	})
	viewer := []string{"Authorization", "Bearer " + viewerToken}

	// Transport: JSON only, from no other origin, and with a token
	initialize := object{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": object{"protocolVersion": "2025-06-18", "capabilities": object{}, "clientInfo": object{"name": "test", "version": "1"}}}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", initialize, "Content-Type", "application/json"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", initialize, append([]string{"Content-Type", "text/plain"}, e.auth...)...); r.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain: %d", r.StatusCode)
	}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", initialize, append([]string{"Content-Type", "application/json", "Origin", "https://evil.example"}, e.auth...)...); r.StatusCode != http.StatusForbidden {
		t.Fatalf("another origin: %d", r.StatusCode)
	}
	if r := e.polo.Get("/_polo_/mcp", e.auth...); r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", r.StatusCode)
	}
	notification := object{"jsonrpc": "2.0", "method": "notifications/initialized"}
	if r := e.polo.Do(nil, http.MethodPost, "/_polo_/mcp", notification, append([]string{"Content-Type", "application/json", "Accept", "application/json, text/event-stream"}, e.auth...)...); r.StatusCode != http.StatusAccepted || len(r.Body) != 0 {
		t.Fatalf("notification: %d %s", r.StatusCode, r.Body)
	}

	// Lifecycle
	res := asObject(t, e.mcpCall("initialize", initialize["params"], e.auth...)["result"])
	if res["protocolVersion"] != "2025-06-18" || asObject(t, res["serverInfo"])["name"] != "polo" || asObject(t, res["capabilities"])["tools"] == nil ||
		!strings.Contains(res["instructions"].(string), "resolve_note") {
		t.Fatalf("initialize = %v", res)
	}
	if res := asObject(t, e.mcpCall("initialize", object{"protocolVersion": "1999-01-01"}, e.auth...)["result"]); res["protocolVersion"] == "" || res["protocolVersion"] == "1999-01-01" {
		t.Fatalf("unknown version answered with %v", res["protocolVersion"])
	}
	if answer := e.mcpCall("ping", nil, e.auth...); answer["result"] == nil {
		t.Fatalf("ping = %v", answer)
	}
	tools := map[string]object{}
	for _, tool := range asArray(t, asObject(t, e.mcpCall("tools/list", nil, e.auth...)["result"])["tools"]) {
		tool := asObject(t, tool)
		tools[tool["name"].(string)] = tool
	}
	for _, name := range []string{"list_notes", "get_note", "reply_to_note", "resolve_note"} {
		if tools[name] == nil || asObject(t, tools[name]["inputSchema"])["type"] != "object" {
			t.Fatalf("tool %s: %v", name, tools[name])
		}
	}
	if answer := e.mcpCall("tools/call", object{"name": "nope"}, e.auth...); answer["error"] == nil {
		t.Fatalf("unknown tool = %v", answer)
	}

	// No notes yet
	if text, isError := e.toolText("list_notes", object{}, e.auth...); isError || !strings.HasPrefix(text, "No open notes") {
		t.Fatalf("list_notes, none: %q", text)
	}
	if text, isError := e.toolText("list_notes", object{"application": "nope"}, e.auth...); !isError || !strings.Contains(text, "app") {
		t.Fatalf("list_notes of an unknown application: %q", text)
	}

	// A note from the helper reaches the agent, with its element and its commit
	session := e.startedSession("main", "")
	note := asObject(t, result(t, e.polo.Do(nil, http.MethodPost, "/_polo_/api/session/"+session["uuid"].(string)+"/notes",
		noteInput("Move the totals below the table", `span "12 folders · 3.1 TiB"`), e.auth...)))
	id := note["id"].(string)
	commit := session["commitID"].(string)
	text, _ := e.toolText("list_notes", object{"application": "app", "branch": "main"}, viewer...)
	mustContain(t, "list_notes", text,
		"1 open note of app on main.", "## app · main", "Polo's remote: "+e.repo.Path, "### Note 1 · id "+id[:8]+" · open",
		"Written by claude on ", "on commit "+commit[:7]+", the head of main now", "Page: `/folders?sort=size` (\"Files\"), window 1300×700",
		`Element: span "12 folders · 3.1 TiB"`, "- selector: `main > section.table span.meta`", "- components (innermost first): FolderTotals ‹ FolderTable",
		"- source: src/folder-table.tsx:42", "> Move the totals below the table")
	full, _ := e.toolText("get_note", object{"id": id[:8]}, viewer...)
	mustContain(t, "get_note", full, "ID: "+id, "```html\n<span class=\"meta\">12 folders · 3.1 TiB</span>\n```", `- attributes: class="meta"`, "- box in the page: x 520, y 140, 180×18")

	// The agent commits: Polo rebuilds main, and the note is behind it
	newCommit := e.repo.Commit("main", "Totals below the table", map[string]string{"totals.txt": "below"})
	e.startedSession("main", newCommit)
	text, _ = e.toolText("list_notes", object{}, e.auth...)
	mustContain(t, "list_notes after a commit", text, "1 commit before the head of main", "main is at "+newCommit[:7]+" (Totals below the table)")

	// Viewers read, builders resolve
	if text, isError := e.toolText("resolve_note", object{"id": id}, viewer...); !isError || !strings.Contains(text, "viewer") {
		t.Fatalf("viewer resolving: %q", text)
	}
	if text, isError := e.toolText("resolve_note", object{"id": "ffffffff"}, e.auth...); !isError || !strings.Contains(text, "no note") {
		t.Fatalf("resolving an unknown note: %q", text)
	}
	text, isError := e.toolText("resolve_note", object{"id": id[:8], "reply": "Moved them below the table in " + newCommit[:7]}, e.auth...)
	if isError || text != "Resolved note 1 ("+id[:8]+") of app · main." {
		t.Fatalf("resolve_note: %q", text)
	}
	notes, _ := e.sessionNotes(e.startedSession("main", newCommit)["uuid"].(string))
	replies := asArray(t, notes[0]["replies"])
	if notes[0]["resolved"] != true || notes[0]["resolvedBy"] != "claude" || len(replies) != 1 || asObject(t, replies[0])["agent"] != true {
		t.Fatalf("note after resolve_note: %v", notes[0])
	}
	if text, _ := e.toolText("list_notes", object{}, e.auth...); !strings.HasPrefix(text, "No open notes") {
		t.Fatalf("open notes after resolving: %q", text)
	}
	text, _ = e.toolText("list_notes", object{"status": "resolved"}, e.auth...)
	mustContain(t, "resolved notes", text, "· resolved", "- claude (agent), ", "Resolved by claude on ")
}
