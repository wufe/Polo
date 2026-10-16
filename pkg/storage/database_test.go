package storage

import (
	"os"
	"path/filepath"
	"testing"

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
