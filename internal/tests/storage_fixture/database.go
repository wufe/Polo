package storage_fixture

import (
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/storage"
)

// NewDB returns an in-memory database
func NewDB(log logging.Logger) storage.Database {
	return storage.NewMemoryDB()
}
