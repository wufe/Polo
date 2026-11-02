package services

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"sync"
	"testing"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

func newNotesService(clock utils.Clock) *NotesService {
	return NewNotesService(storage.NewNotes(storage.NewMemoryDB()), storage.NewApplication(&testEnvironment{}), clock, logging.Discard())
}

func noteOn(t *testing.T, s *NotesService, text string) *models.Note {
	t.Helper()
	session := &models.Session{RWLocker: &sync.RWMutex{}, UUID: "u", ApplicationName: "app", Checkout: "main", CommitID: "c0ffee"}
	note, err := s.Create(session, "simone", NoteInput{Text: text, Element: models.NoteElement{Label: "button", Selector: "button"}})
	if err != nil {
		t.Fatal(err)
	}
	return note
}

func kept(t *testing.T, s *NotesService) map[string]bool {
	t.Helper()
	notes, err := s.List("app", "main")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]bool{}
	for _, n := range notes {
		texts[n.Text] = true
	}
	return texts
}

// Open notes live a year after their last change, resolved ones half a year after their resolution
func TestNotesExpire(t *testing.T) {
	clock := utils.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	s := newNotesService(clock)
	answered := noteOn(t, s, "answered")
	noteOn(t, s, "untouched")
	resolved := noteOn(t, s, "resolved")
	reopened := noteOn(t, s, "reopened")
	s.SetResolved(resolved.ID, true, "simone")
	s.SetResolved(reopened.ID, true, "simone")
	day := 24 * time.Hour

	clock.Advance(179 * day)
	s.Reply(answered.ID, "marta", "Agree", nil, false)
	s.SetResolved(reopened.ID, false, "marta")
	s.Expire()
	if got := kept(t, s); len(got) != 4 {
		t.Fatalf("after 179 days: %v", got)
	}
	clock.Advance(2 * day)
	s.Expire()
	if got := kept(t, s); got["resolved"] || len(got) != 3 {
		t.Fatalf("after 181 days: %v", got)
	}
	clock.Advance(185 * day)
	s.Expire()
	if got := kept(t, s); got["untouched"] || !got["answered"] || !got["reopened"] || len(got) != 2 {
		t.Fatalf("after 366 days: %v", got)
	}
}

func TestNotesExpireEverySixHours(t *testing.T) {
	clock := utils.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	s := newNotesService(clock)
	note := noteOn(t, s, "resolved")
	s.SetResolved(note.ID, true, "simone")
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		s.ExpireNotes(stop)
		close(done)
	}()
	waitForWaiter := func() {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); clock.Waiters() == 0; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the expiry loop does not wait on the clock")
			}
		}
	}
	waitForWaiter()
	clock.Advance(ResolvedNoteLifetime + time.Hour)
	waitForWaiter()
	if got := kept(t, s); len(got) != 0 {
		t.Fatalf("not expired: %v", got)
	}
	close(stop)
	clock.Advance(notesExpiryInterval)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the expiry loop did not stop")
	}
}

// A note may be an image alone; its images, and those of its replies, go with it
func TestNotesKeepTheirImages(t *testing.T) {
	clock := utils.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	s := newNotesService(clock)
	session := &models.Session{RWLocker: &sync.RWMutex{}, UUID: "u", ApplicationName: "app", Checkout: "main", CommitID: "c0ffee"}
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 20)))
	screenshot := b.Bytes()
	create := func(images ...[]byte) (*models.Note, error) {
		inputs := []ImageInput{}
		for _, data := range images {
			inputs = append(inputs, ImageInput{Data: data})
		}
		return s.Create(session, "simone", NoteInput{Images: inputs, Element: models.NoteElement{Label: "button", Selector: "button"}})
	}
	if _, err := create(); !errors.Is(err, models.ErrEmptyNote) {
		t.Fatalf("neither text nor image: %v", err)
	}
	if _, err := create([]byte("<svg></svg>")); !errors.Is(err, models.ErrNoteImage) {
		t.Fatalf("an SVG: %v", err)
	}
	if _, err := create(screenshot, screenshot, screenshot, screenshot, screenshot, screenshot, screenshot); !errors.Is(err, models.ErrNoteImagesCount) {
		t.Fatalf("seven images: %v", err)
	}
	if notes, _ := s.List("app", "main"); len(notes) != 0 {
		t.Fatalf("refused notes kept: %d", len(notes))
	}

	note, err := create(screenshot)
	if err != nil || note.Text != "" || len(note.Images) != 1 || note.Images[0].Width != 40 || note.Images[0].Type != "image/png" {
		t.Fatalf("an image alone: %+v, %v", note, err)
	}
	kind, data, err := s.Image(note.ID, note.Images[0].ID)
	if err != nil || kind != "image/png" || !bytes.Equal(data, screenshot) {
		t.Fatalf("its image: %s %d bytes, %v", kind, len(data), err)
	}
	answered, err := s.Reply(note.ID, "marta", "", []ImageInput{{Data: screenshot}}, false)
	if err != nil || len(answered.Replies) != 1 || len(answered.Replies[0].Images) != 1 {
		t.Fatalf("a reply with an image: %+v, %v", answered, err)
	}
	replyImage := answered.Replies[0].Images[0].ID
	if _, _, err := s.Image(note.ID, replyImage); err != nil {
		t.Fatalf("the reply's image: %v", err)
	}
	// Through another note: none
	other := noteOn(t, s, "other")
	if _, _, err := s.Image(other.ID, replyImage); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("an image through another note: %v", err)
	}

	s.Delete(note.ID)
	if _, _, err := s.Image(note.ID, replyImage); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("the image of a deleted note: %v", err)
	}
	expiring, _ := create(screenshot)
	clock.Advance(366 * 24 * time.Hour)
	s.Expire()
	if _, _, err := s.Image(expiring.ID, expiring.Images[0].ID); !errors.Is(err, ErrNoteNotFound) {
		t.Fatalf("the image of an expired note: %v", err)
	}
}
