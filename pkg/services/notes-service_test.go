package services

import (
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
	s.Reply(answered.ID, "marta", "Agree", false)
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
