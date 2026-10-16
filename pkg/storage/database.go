package storage

import (
	"path/filepath"

	"github.com/dgraph-io/badger/v3"
	"github.com/wufe/polo/pkg/logging"
)

type Database interface {
	GetDB() *badger.DB
}

type DatabaseImpl struct {
	db *badger.DB
}

func NewDB(folder string, log logging.Logger) *DatabaseImpl {
	options := leanBadgerOptions(filepath.Join(folder, "./db"))
	options.Logger = nil
	db, err := badger.Open(options)
	if err != nil {
		log.Panicf("Error while opening database: %s", err.Error())
	}
	return &DatabaseImpl{
		db: db,
	}
}

func (d *DatabaseImpl) GetDB() *badger.DB {
	return d.db
}

// leanBadgerOptions sizes Badger for what Polo stores: a few hundred small session records.
// The memtable must stay above 1/0.15 of the 1 MiB value threshold. The defaults (64 MiB memtables, a 256 MiB block cache, 1 GiB value log files) are
// meant for large databases and cost tens of MiB of memory before storing anything.
func leanBadgerOptions(folder string) badger.Options {
	return badger.DefaultOptions(folder).
		WithMemTableSize(8 << 20).
		WithNumMemtables(2).
		WithNumLevelZeroTables(2).
		WithNumLevelZeroTablesStall(4).
		WithBlockCacheSize(4 << 20).
		WithIndexCacheSize(2 << 20).
		WithValueLogFileSize(16 << 20).
		WithNumCompactors(2)
}
