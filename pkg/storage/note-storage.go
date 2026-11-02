package storage

import (
	"encoding/json"
	"time"

	"github.com/wufe/polo/pkg/models"
)

// Notes keeps the review notes in the database
type Notes struct {
	database Database
}

func NewNotes(database Database) *Notes {
	return &Notes{database: database}
}

// List returns the notes of a checkout of an application, oldest first (see Database.LoadNotes)
func (n *Notes) List(application string, checkout string) ([]*models.Note, error) {
	stored, err := n.database.LoadNotes(application, checkout)
	if err != nil {
		return nil, err
	}
	notes := make([]*models.Note, 0, len(stored))
	for _, data := range stored {
		note := &models.Note{}
		if err := json.Unmarshal(data, note); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, nil
}

// Get returns a note, nil when there is none
func (n *Notes) Get(id string) (*models.Note, error) {
	data, err := n.database.LoadNote(id)
	if err != nil || data == nil {
		return nil, err
	}
	note := &models.Note{}
	if err := json.Unmarshal(data, note); err != nil {
		return nil, err
	}
	return note, nil
}

func (n *Notes) Save(note *models.Note) error {
	data, err := json.Marshal(note)
	if err != nil {
		return err
	}
	record := NoteRecord{ID: note.ID, Application: note.Application, Checkout: note.Checkout, CreatedAt: note.CreatedAt, UpdatedAt: note.UpdatedAt, Data: data}
	if note.Resolved && note.ResolvedAt != nil {
		record.ResolvedAt = *note.ResolvedAt
	}
	return n.database.SaveNote(record)
}

// Expire removes the open notes untouched since openBefore and the notes resolved before
// resolvedBefore, and returns how many it removed
func (n *Notes) Expire(openBefore time.Time, resolvedBefore time.Time) (int64, error) {
	return n.database.DeleteExpiredNotes(openBefore, resolvedBefore)
}

func (n *Notes) Delete(id string) error {
	return n.database.DeleteNote(id)
}

// SaveImages keeps the bytes of images of a note
func (n *Notes) SaveImages(noteID string, images []models.NoteImage, data [][]byte, at time.Time) error {
	records := make([]NoteImageRecord, 0, len(images))
	for i, image := range images {
		records = append(records, NoteImageRecord{ID: image.ID, NoteID: noteID, Type: image.Type, Data: data[i], CreatedAt: at})
	}
	return n.database.SaveNoteImages(records)
}

// Image returns the type and the bytes of an image of a note; nil when there is none
func (n *Notes) Image(noteID string, id string) (*NoteImageRecord, error) {
	return n.database.LoadNoteImage(noteID, id)
}
