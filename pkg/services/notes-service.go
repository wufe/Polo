package services

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

var (
	ErrNoteNotFound  = errors.New("Note not found")
	ErrAmbiguousNote = errors.New("More than one note starts with that ID")
)

// behindLimit is how many ancestors of a commit are looked through for the commit of a note
const behindLimit = 500

// How long the notes are kept: an open note a year after its last change (written, answered,
// opened again), a resolved one half a year after it was resolved
const (
	OpenNoteLifetime     = 365 * 24 * time.Hour
	ResolvedNoteLifetime = 180 * 24 * time.Hour
	// notesExpiryInterval is how often the expired notes are looked for
	notesExpiryInterval = 6 * time.Hour
)

// NotesService keeps the review notes left on the pages of the sessions (the helper's review
// mode): the helper reads and writes them, coding agents too, through the MCP server
type NotesService struct {
	notes        *storage.Notes
	applications *storage.Application
	clock        utils.Clock
	log          logging.Logger
	// mu serializes the changes: a note is read, changed and saved again
	mu sync.Mutex
	// behind remembers the distances between commits (they never change)
	behindMu sync.Mutex
	behind   map[string]int
}

func NewNotesService(notes *storage.Notes, applications *storage.Application, clock utils.Clock, log logging.Logger) *NotesService {
	return &NotesService{notes: notes, applications: applications, clock: clock, log: log, behind: map[string]int{}}
}

// NoteView is a note seen from a commit of its checkout
type NoteView struct {
	*models.Note
	// Behind counts the commits from the commit of the note to the one it is seen from:
	// 0 on the same commit, -1 when that is unknown (it is not among its ancestors)
	Behind int `json:"behind"`
}

// NoteInput is what the helper sends for a new note
type NoteInput struct {
	Text    string             `json:"text"`
	Images  []ImageInput       `json:"images"`
	Page    models.NotePage    `json:"page"`
	Element models.NoteElement `json:"element"`
}

// ImageInput is an image pasted in a note or a reply: its bytes (base64 in JSON), compressed
// by the helper; Polo reads its type from them
type ImageInput struct {
	Data []byte `json:"data"`
}

// readImages checks the images sent with a note or a reply, and gives them their IDs
func readImages(inputs []ImageInput) ([]models.NoteImage, [][]byte, error) {
	if len(inputs) > models.NoteImagesLimit {
		return nil, nil, models.ErrNoteImagesCount
	}
	images, data := []models.NoteImage{}, [][]byte{}
	for _, input := range inputs {
		image, err := models.ReadNoteImage(input.Data)
		if err != nil {
			return nil, nil, err
		}
		image.ID = uuid.NewString()
		images, data = append(images, image), append(data, input.Data)
	}
	return images, data, nil
}

// List returns the notes of a checkout of an application (every checkout when empty, every
// application too when both are), oldest first
func (s *NotesService) List(application string, checkout string) ([]*models.Note, error) {
	return s.notes.List(application, checkout)
}

// Seen returns the notes of a checkout as seen from one of its commits
func (s *NotesService) Seen(application string, checkout string, commit string) ([]NoteView, error) {
	notes, err := s.notes.List(application, checkout)
	if err != nil {
		return nil, err
	}
	views := make([]NoteView, 0, len(notes))
	for _, note := range notes {
		views = append(views, NoteView{Note: note, Behind: s.Behind(application, note.CommitID, commit)})
	}
	return views, nil
}

// Behind counts the commits from commit to head in an application (-1 when unknown)
func (s *NotesService) Behind(application string, commit string, head string) int {
	if commit == head {
		return 0
	}
	key := application + "\x00" + commit + "\x00" + head
	s.behindMu.Lock()
	distance, ok := s.behind[key]
	s.behindMu.Unlock()
	if ok {
		return distance
	}
	app := s.applications.Get(application)
	if app == nil || commit == "" || head == "" {
		return -1
	}
	distance = app.CommitsBetween(commit, head, behindLimit)
	s.behindMu.Lock()
	if len(s.behind) > 10000 {
		s.behind = map[string]int{}
	}
	s.behind[key] = distance
	s.behindMu.Unlock()
	return distance
}

// Create adds a note to the checkout of a session, on its commit
func (s *NotesService) Create(session *models.Session, author string, input NoteInput) (*models.Note, error) {
	session.RLock()
	application, checkout, commit, sessionUUID := session.ApplicationName, session.Checkout, session.CommitID, session.UUID
	session.RUnlock()
	images, data, err := readImages(input.Images)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	note := &models.Note{
		ID:          uuid.NewString(),
		Application: application,
		Checkout:    checkout,
		CommitID:    commit,
		Session:     sessionUUID,
		Text:        input.Text,
		Images:      images,
		Author:      author,
		CreatedAt:   now,
		UpdatedAt:   now,
		Page:        input.Page,
		Element:     input.Element,
		Replies:     []models.NoteReply{},
	}
	if err := note.Clean(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	notes, err := s.notes.List(application, checkout)
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		if n.Number > note.Number {
			note.Number = n.Number
		}
	}
	note.Number++
	// The images first: a note never lists an image Polo does not have
	if len(images) > 0 {
		if err := s.notes.SaveImages(note.ID, images, data, now); err != nil {
			return nil, err
		}
	}
	if err := s.notes.Save(note); err != nil {
		s.notes.Delete(note.ID)
		return nil, err
	}
	s.log.Infof("[%s %s] Note %d on %s by %s%s", application, checkout, note.Number, note.Element.Label, displayAuthor(author), withImages(len(images)))
	return note, nil
}

// Reply adds a reply to a note, with its images
func (s *NotesService) Reply(id string, author string, text string, inputs []ImageInput, agent bool) (*models.Note, error) {
	images, data, err := readImages(inputs)
	if err != nil {
		return nil, err
	}
	text, err = models.CleanReply(text, len(images))
	if err != nil {
		return nil, err
	}
	return s.change(id, func(note *models.Note) error {
		if len(images) > 0 {
			if err := s.notes.SaveImages(note.ID, images, data, s.clock.Now()); err != nil {
				return err
			}
		}
		note.Replies = append(note.Replies, models.NoteReply{Author: author, Text: text, Images: images, CreatedAt: s.clock.Now(), Agent: agent})
		return nil
	})
}

// Image returns an image of a note: its type and its bytes (ErrNoteNotFound when the note has
// no such image)
func (s *NotesService) Image(noteID string, id string) (string, []byte, error) {
	image, err := s.notes.Image(noteID, strings.ToLower(id))
	if err != nil {
		return "", nil, err
	}
	if image == nil {
		return "", nil, ErrNoteNotFound
	}
	return image.Type, image.Data, nil
}

func withImages(count int) string {
	switch count {
	case 0:
		return ""
	case 1:
		return ", with an image"
	}
	return fmt.Sprintf(", with %d images", count)
}

// SetResolved resolves a note, or opens it again
func (s *NotesService) SetResolved(id string, resolved bool, by string) (*models.Note, error) {
	return s.change(id, func(note *models.Note) error {
		note.Resolved = resolved
		note.ResolvedAt, note.ResolvedBy = nil, ""
		if resolved {
			now := s.clock.Now()
			note.ResolvedAt, note.ResolvedBy = &now, by
		}
		return nil
	})
}

func (s *NotesService) change(id string, change func(note *models.Note) error) (*models.Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	note, err := s.find(id)
	if err != nil {
		return nil, err
	}
	if err := change(note); err != nil {
		return nil, err
	}
	note.UpdatedAt = s.clock.Now()
	if err := s.notes.Save(note); err != nil {
		return nil, err
	}
	return note, nil
}

func (s *NotesService) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	note, err := s.find(id)
	if err != nil {
		return err
	}
	return s.notes.Delete(note.ID)
}

// Find returns a note by its ID, or by the beginning of it (6 characters at least)
func (s *NotesService) Find(id string) (*models.Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.find(id)
}

func (s *NotesService) find(id string) (*models.Note, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return nil, ErrNoteNotFound
	}
	note, err := s.notes.Get(id)
	if note != nil || err != nil {
		return note, err
	}
	if len(id) < 6 {
		return nil, ErrNoteNotFound
	}
	notes, err := s.notes.List("", "")
	if err != nil {
		return nil, err
	}
	var found *models.Note
	for _, n := range notes {
		if strings.HasPrefix(n.ID, id) {
			if found != nil {
				return nil, ErrAmbiguousNote
			}
			found = n
		}
	}
	if found == nil {
		return nil, ErrNoteNotFound
	}
	return found, nil
}

// Expire removes the notes past their lifetime (OpenNoteLifetime, ResolvedNoteLifetime)
func (s *NotesService) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	removed, err := s.notes.Expire(now.Add(-OpenNoteLifetime), now.Add(-ResolvedNoteLifetime))
	if err != nil {
		s.log.Warnf("Removing the expired review notes: %s", err)
	} else if removed > 0 {
		s.log.Infof("Removed %d review notes: resolved more than 180 days ago, or open and untouched for a year", removed)
	}
}

// ExpireNotes removes the expired notes now, then every six hours until stop is closed
func (s *NotesService) ExpireNotes(stop <-chan struct{}) {
	for {
		s.Expire()
		select {
		case <-stop:
			return
		case <-s.clock.After(notesExpiryInterval):
		}
	}
}

func displayAuthor(author string) string {
	if author == "" {
		return "somebody"
	}
	return author
}
