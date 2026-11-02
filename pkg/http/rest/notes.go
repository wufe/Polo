package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/julienschmidt/httprouter"
	response_builder "github.com/wufe/polo/internal/rest/response-builder"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/http/routing"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/services"
)

// maxNoteBody is the largest note or reply the helper may send: the note itself (the element's
// HTML is cut to 4 KB) and its images, in base64
const maxNoteBody = 256<<10 + models.NoteImagesLimit*(models.NoteImageLimit*4/3+4)

// The review notes of the helper: who reads, writes, answers, resolves and deletes them is what
// the roles say of their application (read_notes, write_notes, reply_notes, resolve_notes,
// delete_notes; coding agents use them through the MCP server: see pkg/mcp)
func (h *Handler) registerNotes(router *httprouter.Router, query *services.QueryService, notes *services.NotesService) {
	router.GET("/_polo_/api/session/:uuid/notes", h.getSessionNotes(query, notes))
	router.POST("/_polo_/api/session/:uuid/notes", h.addSessionNote(query, notes))
	router.POST("/_polo_/api/notes/:id/replies", h.replyToNote(notes))
	router.PATCH("/_polo_/api/notes/:id", h.updateNote(notes))
	router.DELETE("/_polo_/api/notes/:id", h.deleteNote(notes))
	// The images pasted in a note and its replies: who reads the note sees them
	router.GET("/_polo_/api/notes/:id/images/:image", h.getNoteImage(notes))
}

// SessionNotesResponseObject are the notes of the checkout of a session, seen from its commit
type SessionNotesResponseObject struct {
	Notes []services.NoteView `json:"notes"`
	// CanWrite tells whether the sender may add, answer, resolve and delete notes
	CanWrite bool `json:"canWrite"`
	// You is the name the sender's notes get (empty without global.auth)
	You string `json:"you"`
}

func (h *Handler) getSessionNotes(query *services.QueryService, notes *services.NotesService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		session := query.GetAliveSession(p.ByName("uuid"))
		if session == nil {
			write(h.r.NotFound())
			return
		}
		session.RLock()
		application, checkout, commit := session.ApplicationName, session.Checkout, session.CommitID
		session.RUnlock()
		if !auth.Can(r, application, checkout, auth.ReadNotes) {
			h.notAllowed(w, r, "only who may read the notes here reads them")
			return
		}
		views, err := notes.Seen(application, checkout, commit)
		if err != nil {
			write(h.r.ServerError(err.Error()))
			return
		}
		write(h.r.Ok(SessionNotesResponseObject{Notes: views, CanWrite: auth.Can(r, application, checkout, auth.WriteNotes), You: author(r)}))
	}
}

func (h *Handler) addSessionNote(query *services.QueryService, notes *services.NotesService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		write := h.r.Write(w)
		session := query.GetAliveSession(p.ByName("uuid"))
		if session == nil {
			write(h.r.NotFound())
			return
		}
		if application, checkout := routing.SessionPlace(session); !auth.Can(r, application, checkout, auth.WriteNotes) {
			h.notAllowed(w, r, "only who may write notes here writes them")
			return
		}
		var input services.NoteInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxNoteBody)).Decode(&input); err != nil {
			write(h.r.BadRequest())
			return
		}
		note, err := notes.Create(session, author(r), input)
		h.writeNote(w, note, err)
	}
}

func (h *Handler) replyToNote(notes *services.NotesService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if !h.mayOnNote(w, r, notes, p.ByName("id"), auth.ReplyNotes) {
			return
		}
		input := struct {
			Text   string                `json:"text"`
			Images []services.ImageInput `json:"images"`
		}{}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxNoteBody)).Decode(&input); err != nil {
			h.r.Write(w)(h.r.BadRequest())
			return
		}
		note, err := notes.Reply(p.ByName("id"), author(r), input.Text, input.Images, false)
		h.writeNote(w, note, err)
	}
}

func (h *Handler) getNoteImage(notes *services.NotesService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		note, err := notes.Find(p.ByName("id"))
		if err != nil {
			h.writeNote(w, nil, err)
			return
		}
		if !auth.Can(r, note.Application, note.Checkout, auth.ReadNotes) {
			h.notAllowed(w, r, "only who may read the notes here sees their images")
			return
		}
		kind, data, err := notes.Image(note.ID, p.ByName("image"))
		if err != nil {
			h.writeNote(w, nil, err)
			return
		}
		// An image never changes: the browser keeps it, for its user only. Nothing in it runs
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		if r.Method != http.MethodHead {
			w.Write(data)
		}
	}
}

func (h *Handler) updateNote(notes *services.NotesService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if !h.mayOnNote(w, r, notes, p.ByName("id"), auth.ResolveNotes) {
			return
		}
		input := struct {
			Resolved *bool `json:"resolved"`
		}{}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxNoteBody)).Decode(&input); err != nil || input.Resolved == nil {
			h.r.Write(w)(h.r.BadRequest())
			return
		}
		note, err := notes.SetResolved(p.ByName("id"), *input.Resolved, author(r))
		h.writeNote(w, note, err)
	}
}

func (h *Handler) deleteNote(notes *services.NotesService) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if !h.mayOnNote(w, r, notes, p.ByName("id"), auth.DeleteNotes) {
			return
		}
		h.writeNote(w, nil, notes.Delete(p.ByName("id")))
	}
}

// mayOnNote tells whether the sender may do that with a note, as the roles of its application
// say; it answers when not (a missing note: 404)
func (h *Handler) mayOnNote(w http.ResponseWriter, r *http.Request, notes *services.NotesService, id string, capability auth.Capability) bool {
	note, err := notes.Find(id)
	if err != nil {
		h.writeNote(w, nil, err)
		return false
	}
	if !auth.Can(r, note.Application, note.Checkout, capability) {
		h.notAllowed(w, r, "the roles do not let you do that with this note")
		return false
	}
	return true
}

func (h *Handler) writeNote(w http.ResponseWriter, note *models.Note, err error) {
	write := h.r.Write(w)
	switch {
	case errors.Is(err, services.ErrNoteNotFound):
		write(h.r.NotFound())
	case errors.Is(err, models.ErrEmptyNote), errors.Is(err, services.ErrAmbiguousNote):
		write(h.r.BadRequest())
	case errors.Is(err, models.ErrNoteImage):
		h.refuseImage(w, err, "invalid_image")
	case errors.Is(err, models.ErrNoteImageSize):
		h.refuseImage(w, err, "image_too_large")
	case errors.Is(err, models.ErrNoteImagesCount):
		h.refuseImage(w, err, "too_many_images")
	case err != nil:
		write(h.r.ServerError(err.Error()))
	case note == nil:
		write(h.r.Ok(nil))
	default:
		write(h.r.Ok(note))
	}
}

// refuseImage answers an image Polo does not take, with the reason
func (h *Handler) refuseImage(w http.ResponseWriter, err error, reason string) {
	failure := response_builder.ResponseObjectWithFailingReason{ResponseObject: response_builder.ResponseObject{Message: err.Error()}, Reason: reason}
	h.r.Write(w)(h.r.BuildResponse(failure, http.StatusBadRequest))
}

// author is who signed the request in (empty without global.auth)
func author(r *http.Request) string {
	if identity := auth.FromRequest(r); identity != nil {
		return identity.Name
	}
	return ""
}
