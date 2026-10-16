package storage

import (
	"testing"

	"github.com/dgraph-io/badger/v3"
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
