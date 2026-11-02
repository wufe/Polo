package storage

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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

// A database made before the schema had versions (v2 until the users) keeps what it has, gets
// the tables after it, and is at the last version; opening it again changes nothing
func TestDatabasesWithoutVersionsAreMigrated(t *testing.T) {
	folder := t.TempDir()
	old, err := sql.Open("sqlite", "file:"+filepath.Join(folder, databaseFile))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE sessions (uuid TEXT PRIMARY KEY, data BLOB NOT NULL, updated_at INTEGER NOT NULL);
		CREATE TABLE notes (id TEXT PRIMARY KEY, application TEXT NOT NULL, checkout TEXT NOT NULL, data BLOB NOT NULL,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, resolved_at INTEGER NOT NULL DEFAULT 0);
		CREATE INDEX notes_by_checkout ON notes (application, checkout);
		INSERT INTO sessions VALUES ('one', '{"uuid":"one"}', 1);
		INSERT INTO notes VALUES ('n', 'app', 'main', '{"id":"n"}', 1, 1, 0)`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		db := NewDB(folder, logging.Discard())
		if stored, _ := db.LoadSessions(); string(stored["one"]) != `{"uuid":"one"}` {
			t.Fatalf("sessions = %v", stored)
		}
		if note, _ := db.LoadNote("n"); string(note) != `{"id":"n"}` {
			t.Fatalf("note = %s", note)
		}
		if users, err := db.LoadUsers(); err != nil || len(users) != 0 {
			t.Fatalf("users = %v, %v", users, err)
		}
		var version int
		db.(*sqliteDatabase).db.QueryRow(`PRAGMA user_version`).Scan(&version)
		db.Close()
		if version != len(migrations) {
			t.Fatalf("schema version %d, want %d", version, len(migrations))
		}
	}
}

// A database a later Polo migrated further opens, with a warning, and keeps its version
func TestDatabasesOfALaterPoloOpen(t *testing.T) {
	folder := t.TempDir()
	db := NewDB(folder, logging.Discard())
	db.SaveSession("one", []byte(`{}`))
	db.(*sqliteDatabase).db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations)+3))
	db.Close()

	var log bytes.Buffer
	db = NewDB(folder, logging.New(&log, slog.LevelInfo))
	defer db.Close()
	if stored, _ := db.LoadSessions(); len(stored) != 1 {
		t.Fatalf("sessions = %v", stored)
	}
	if !strings.Contains(log.String(), "schema of a later Polo") {
		t.Fatalf("log = %q", log.String())
	}
	var version int
	db.(*sqliteDatabase).db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if version != len(migrations)+3 {
		t.Fatalf("schema version %d", version)
	}
}

func TestSQLiteDatabaseKeepsUsers(t *testing.T) {
	db := NewDB(t.TempDir(), logging.Discard())
	defer db.Close()
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	save := func(user UserRecord) error {
		user.CreatedAt, user.UpdatedAt = at, at
		return db.SaveUser(user)
	}
	if err := save(UserRecord{ID: "1", Name: "simone", PasswordHash: "$argon2id$x", Role: "admin", Stamp: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := save(UserRecord{ID: "2", Name: "Bob", Role: "viewer", Stamp: "b", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	// A name is taken whatever its case, by a new user as by another one renamed
	if err := save(UserRecord{ID: "3", Name: "SIMONE", Role: "builder", Stamp: "c"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("new user with a taken name: %v", err)
	}
	if err := save(UserRecord{ID: "2", Name: "Simone", Role: "viewer", Stamp: "b"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("user renamed to a taken name: %v", err)
	}
	// Saved again: replaced, its creation kept
	at = at.Add(time.Hour)
	if err := db.SaveUser(UserRecord{ID: "1", Name: "simone", PasswordHash: "$argon2id$y", Role: "builder", Stamp: "d", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	users, err := db.LoadUsers()
	if err != nil || len(users) != 2 {
		t.Fatalf("users = %v, %v", users, err)
	}
	bob, simone := users[0], users[1]
	if bob.Name != "Bob" || !bob.Disabled || bob.Role != "viewer" {
		t.Fatalf("first by name = %+v", bob)
	}
	if simone.PasswordHash != "$argon2id$y" || simone.Role != "builder" || simone.Stamp != "d" || simone.Disabled ||
		!simone.CreatedAt.Equal(at.Add(-time.Hour)) || !simone.UpdatedAt.Equal(at) {
		t.Fatalf("updated user = %+v", simone)
	}
	if err := db.DeleteUser("2"); err != nil {
		t.Fatal(err)
	}
	if users, _ := db.LoadUsers(); len(users) != 1 || users[0].ID != "1" {
		t.Fatalf("users after the deletion = %v", users)
	}
}

func TestSQLiteDatabaseKeepsKeys(t *testing.T) {
	db := NewDB(t.TempDir(), logging.Discard())
	defer db.Close()
	if value, err := db.LoadKey("cookie"); value != nil || err != nil {
		t.Fatalf("missing key = %v, %v", value, err)
	}
	// The first value stays
	if value, err := db.EnsureKey("cookie", []byte("first")); string(value) != "first" || err != nil {
		t.Fatalf("ensured = %q, %v", value, err)
	}
	if value, _ := db.EnsureKey("cookie", []byte("second")); string(value) != "first" {
		t.Fatalf("ensured again = %q", value)
	}
	if err := db.SaveKey("cookie", []byte("third")); err != nil {
		t.Fatal(err)
	}
	if value, _ := db.LoadKey("cookie"); string(value) != "third" {
		t.Fatalf("saved = %q", value)
	}
}

func TestSQLiteDatabaseKeepsAPIKeys(t *testing.T) {
	db := NewDB(t.TempDir(), logging.Discard())
	defer db.Close()
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	key := APIKeyRecord{ID: "k1", UserID: "u1", Name: "claude", Hash: []byte("hash-1"), Prefix: "polo_AbCd", Capabilities: []string{"read_notes", "resolve_notes"}, CreatedAt: at}
	if err := db.SaveAPIKey(key); err != nil {
		t.Fatal(err)
	}
	db.SaveAPIKey(APIKeyRecord{ID: "k2", UserID: "u1", Name: "ci", Hash: []byte("hash-2"), Prefix: "polo_EfGh", Applications: []string{"app"}, CreatedAt: at.Add(time.Hour), ExpiresAt: at.Add(48 * time.Hour)})
	db.SaveAPIKey(APIKeyRecord{ID: "k3", UserID: "u2", Name: "other", Hash: []byte("hash-3"), Prefix: "polo_IjKl", CreatedAt: at})
	if err := db.SaveAPIKey(APIKeyRecord{ID: "k4", UserID: "u2", Name: "same hash", Hash: []byte("hash-3"), CreatedAt: at}); err == nil {
		t.Fatal("two keys with one hash")
	}
	keys, err := db.LoadAPIKeys("u1")
	if err != nil || len(keys) != 2 || keys[0].ID != "k2" || !keys[0].ExpiresAt.Equal(at.Add(48*time.Hour)) || len(keys[0].Applications) != 1 {
		t.Fatalf("u1's keys = %+v, %v", keys, err)
	}
	found, _ := db.LoadAPIKey([]byte("hash-1"))
	if found == nil || found.Name != "claude" || len(found.Capabilities) != 2 || !found.LastUsedAt.IsZero() {
		t.Fatalf("by hash = %+v", found)
	}
	db.TouchAPIKey("k1", at.Add(time.Minute))
	if found, _ := db.LoadAPIKey([]byte("hash-1")); !found.LastUsedAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("last used = %v", found.LastUsedAt)
	}
	if missing, err := db.LoadAPIKey([]byte("nope")); missing != nil || err != nil {
		t.Fatalf("missing = %+v, %v", missing, err)
	}
	db.DeleteAPIKeys("u1", "k1", "k3") // k3 is u2's: left
	if keys, _ := db.LoadAPIKeys("u2"); len(keys) != 1 {
		t.Fatal("another user's key was deleted")
	}
	db.DeleteAPIKeys("u1")
	if keys, _ := db.LoadAPIKeys("u1"); len(keys) != 0 {
		t.Fatalf("after deleting all: %v", keys)
	}
}

// The notes written before Polo kept images stay, as they were, when the database gets the
// images' table
func TestNotesOfBeforeTheImagesStay(t *testing.T) {
	folder := t.TempDir()
	old, err := sql.Open("sqlite", fileDSN(folder))
	if err != nil {
		t.Fatal(err)
	}
	for version, migration := range migrations[:5] {
		if _, err := old.Exec(migration); err != nil {
			t.Fatalf("migration %d: %v", version+1, err)
		}
	}
	note := `{"id":"n1","number":1,"application":"app","checkout":"main","commitID":"c0ffee","session":"u","text":"Bigger title",` +
		`"author":"simone","createdAt":"2026-10-28T16:28:00Z","updatedAt":"2026-10-28T16:28:00Z","page":{"url":"/","viewport":{"width":1,"height":1}},` +
		`"element":{"label":"h1","selector":"h1","path":"h1","tag":"h1","rect":{"x":0,"y":0,"width":1,"height":1}},` +
		`"replies":[{"author":"agent","text":"Done","createdAt":"2026-10-29T10:00:00Z","agent":true}],"resolved":false}`
	if _, err := old.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO notes (id, application, checkout, data, created_at, updated_at) VALUES ('n1', 'app', 'main', ?, 1, ?)`,
		note, time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}
	old.Close()

	db, err := OpenDB(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	notes, err := NewNotes(db).List("app", "main")
	if err != nil || len(notes) != 1 || notes[0].Text != "Bigger title" || len(notes[0].Replies) != 1 || notes[0].Images != nil {
		t.Fatalf("the note of before: %+v, %v", notes, err)
	}
	if removed, err := db.DeleteExpiredNotes(time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)); err != nil || removed != 0 {
		t.Fatalf("expiring: %d, %v", removed, err)
	}
	if data, _ := db.LoadNote("n1"); string(data) != note {
		t.Fatalf("its JSON changed: %s", data)
	}
}
