package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v3"
	"github.com/wufe/polo/pkg/logging"
)

// Databases created by earlier versions, with Badger's default options,
// must open and read with the lean ones
func TestLeanOptionsOpenDatabasesCreatedWithTheDefaults(t *testing.T) {
	dir := t.TempDir()
	db, err := badger.Open(badger.DefaultOptions(dir).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	db.Update(func(txn *badger.Txn) error {
		return txn.Set([]byte("session/1"), []byte(`{"uuid":"1"}`))
	})
	db.Close()

	db, err = badger.Open(leanBadgerOptions(dir).WithLogger(nil))
	if err != nil {
		t.Fatalf("cannot reopen with the lean options: %v", err)
	}
	defer db.Close()
	err = db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte("session/1"))
		if err != nil {
			return err
		}
		return item.Value(func(v []byte) error {
			if string(v) != `{"uuid":"1"}` {
				t.Fatalf("read %q", v)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteDatabase(t *testing.T) {
	db := NewDB(t.TempDir(), logging.Discard())
	defer db.Close()
	db.SaveSession("a", []byte(`{"uuid":"a"}`))
	db.SaveSession("b", []byte(`{"uuid":"b"}`))
	db.SaveSession("a", []byte(`{"uuid":"a","v":2}`))
	if err := db.DeleteSessions("b", "unknown"); err != nil {
		t.Fatal(err)
	}
	stored, err := db.LoadSessions()
	if err != nil || len(stored) != 1 || string(stored["a"]) != `{"uuid":"a","v":2}` {
		t.Fatalf("stored = %v, %v", stored, err)
	}
}

// The sessions of a Badger database left by v1 are moved to SQLite, once
func TestBadgerDatabasesAreMigrated(t *testing.T) {
	folder := t.TempDir()
	old, err := badger.Open(badger.DefaultOptions(filepath.Join(folder, "db")).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	old.Update(func(txn *badger.Txn) error {
		txn.Set([]byte("session/one"), []byte(`{"uuid":"one"}`))
		return txn.Set([]byte("other/key"), []byte(`ignored`))
	})
	old.Close()

	db := NewDB(folder, logging.Discard())
	stored, _ := db.LoadSessions()
	if len(stored) != 1 || string(stored["one"]) != `{"uuid":"one"}` {
		t.Fatalf("migrated sessions = %v", stored)
	}
	db.Close()
	if _, err := os.Stat(filepath.Join(folder, "db")); !os.IsNotExist(err) {
		t.Fatal("the Badger folder was not renamed after the migration")
	}
	matches, _ := filepath.Glob(filepath.Join(folder, "db.migrated-*"))
	if len(matches) != 1 {
		t.Fatalf("migrated folders = %v", matches)
	}
	// Opening again does not migrate anything else
	db = NewDB(folder, logging.Discard())
	defer db.Close()
	if stored, _ := db.LoadSessions(); len(stored) != 1 {
		t.Fatalf("sessions after reopening = %v", stored)
	}
}

func TestSQLiteDatabaseKeepsNotesByCheckout(t *testing.T) {
	db := NewDB(t.TempDir(), logging.Discard())
	defer db.Close()
	at := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	save := func(id, application, checkout, data string) {
		t.Helper()
		if err := db.SaveNote(NoteRecord{ID: id, Application: application, Checkout: checkout, CreatedAt: at, UpdatedAt: at, Data: []byte(data)}); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Second)
	}
	save("1", "app", "main", `{"id":"1"}`)
	save("2", "app", "feature", `{"id":"2"}`)
	save("3", "other", "main", `{"id":"3"}`)
	save("1", "app", "main", `{"id":"1","v":2}`)
	count := func(application, checkout string) int {
		t.Helper()
		notes, err := db.LoadNotes(application, checkout)
		if err != nil {
			t.Fatal(err)
		}
		return len(notes)
	}
	if count("app", "main") != 1 || count("app", "") != 2 || count("", "") != 3 || count("app", "nope") != 0 {
		t.Fatalf("app·main %d, app %d, all %d", count("app", "main"), count("app", ""), count("", ""))
	}
	// Updated in place, still first (in the order they were written)
	if notes, _ := db.LoadNotes("", ""); string(notes[0]) != `{"id":"1","v":2}` {
		t.Fatalf("first note = %s", notes[0])
	}
	if err := db.DeleteNote("2"); err != nil {
		t.Fatal(err)
	}
	if data, err := db.LoadNote("2"); data != nil || err != nil {
		t.Fatalf("deleted note = %s, %v", data, err)
	}
	if data, _ := db.LoadNote("3"); string(data) != `{"id":"3"}` {
		t.Fatalf("note 3 = %s", data)
	}
}

// Open notes expire after their last change, resolved ones after their resolution
func TestSQLiteDatabaseDeletesExpiredNotes(t *testing.T) {
	db := NewDB(t.TempDir(), logging.Discard())
	defer db.Close()
	day := func(n int) time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }
	notes := []NoteRecord{
		{ID: "open-old", UpdatedAt: day(0)},
		{ID: "open-touched", UpdatedAt: day(20)},
		{ID: "resolved-old", UpdatedAt: day(30), ResolvedAt: day(5)},
		{ID: "resolved-new", UpdatedAt: day(30), ResolvedAt: day(25)},
	}
	for _, n := range notes {
		n.Application, n.Checkout, n.CreatedAt, n.Data = "app", "main", day(0), []byte(`{}`)
		if err := db.SaveNote(n); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := db.DeleteExpiredNotes(day(10), day(10))
	if err != nil || removed != 2 {
		t.Fatalf("removed %d, %v", removed, err)
	}
	for id, kept := range map[string]bool{"open-old": false, "open-touched": true, "resolved-old": false, "resolved-new": true} {
		if data, _ := db.LoadNote(id); (data != nil) != kept {
			t.Errorf("%s kept: %v", id, data != nil)
		}
	}
}
