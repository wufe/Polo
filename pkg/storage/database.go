package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v3"
	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/logging"
	_ "modernc.org/sqlite"
)

// Database persists the alive sessions, so that a restarted Polo resumes them, and the
// review notes left on them
type Database interface {
	// LoadSessions returns every stored session, as the JSON it was saved as
	LoadSessions() (map[string][]byte, error)
	SaveSession(uuid string, data []byte) error
	DeleteSessions(uuids ...string) error
	// LoadNotes returns the notes of a checkout of an application, oldest first, as the JSON
	// they were saved as: every checkout when checkout is empty, every note when both are
	LoadNotes(application string, checkout string) ([][]byte, error)
	// LoadNote returns a note, nil when there is none
	LoadNote(id string) ([]byte, error)
	SaveNote(note NoteRecord) error
	DeleteNote(id string) error
	// DeleteExpiredNotes removes the open notes untouched since openBefore, and the notes
	// resolved before resolvedBefore; it returns how many it removed
	DeleteExpiredNotes(openBefore time.Time, resolvedBefore time.Time) (int64, error)
	Close() error
}

// NoteRecord is a note as the database keeps it: the JSON of the note, and what it is found
// and expired by
type NoteRecord struct {
	ID          string
	Application string
	Checkout    string
	CreatedAt   time.Time
	// UpdatedAt is its last change (written, answered, resolved, opened again)
	UpdatedAt time.Time
	// ResolvedAt is zero while the note is open
	ResolvedAt time.Time
	Data       []byte
}

// databaseFile is the SQLite database, in Polo's folder.
// Versions before v2 stored sessions in a Badger folder named "db": it gets migrated.
const databaseFile = "polo.db"

type sqliteDatabase struct {
	db *sql.DB
}

// NewDB opens (creating it if needed) the database in folder, migrating the
// sessions of a Badger database left by an earlier version
func NewDB(folder string, log logging.Logger) Database {
	database, err := openSQLite("file:" + filepath.Join(folder, databaseFile) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		log.Panicf("Error while opening database: %s", err.Error())
	}
	migrateBadger(filepath.Join(folder, "db"), database, log)
	return database
}

// NewMemoryDB returns a database living in memory only (tests use it)
func NewMemoryDB() Database {
	database, err := openSQLite("file:" + uuid.NewString() + "?mode=memory&cache=shared")
	if err != nil {
		panic(err)
	}
	return database
}

func openSQLite(dsn string) (*sqliteDatabase, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: writes are rare and small, and an in-memory database lives in it
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS sessions (
		uuid TEXT PRIMARY KEY,
		data BLOB NOT NULL,
		updated_at INTEGER NOT NULL
	)`)
	// The review notes, by application and checkout; the times are Unix nanoseconds
	// (resolved_at is 0 while the note is open)
	if err == nil {
		_, err = db.Exec(`CREATE TABLE IF NOT EXISTS notes (
			id TEXT PRIMARY KEY,
			application TEXT NOT NULL,
			checkout TEXT NOT NULL,
			data BLOB NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			resolved_at INTEGER NOT NULL DEFAULT 0
		);
		CREATE INDEX IF NOT EXISTS notes_by_checkout ON notes (application, checkout)`)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &sqliteDatabase{db: db}, nil
}

func (d *sqliteDatabase) LoadSessions() (map[string][]byte, error) {
	rows, err := d.db.Query(`SELECT uuid, data FROM sessions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := map[string][]byte{}
	for rows.Next() {
		var id string
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		sessions[id] = data
	}
	return sessions, rows.Err()
}

func (d *sqliteDatabase) SaveSession(uuid string, data []byte) error {
	_, err := d.db.Exec(`INSERT INTO sessions (uuid, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(uuid) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`,
		uuid, data, time.Now().Unix())
	return err
}

func (d *sqliteDatabase) DeleteSessions(uuids ...string) error {
	if len(uuids) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(uuids)), ",")
	args := make([]interface{}, len(uuids))
	for i, id := range uuids {
		args[i] = id
	}
	_, err := d.db.Exec(`DELETE FROM sessions WHERE uuid IN (`+placeholders+`)`, args...)
	return err
}

func (d *sqliteDatabase) LoadNotes(application string, checkout string) ([][]byte, error) {
	query, args := `SELECT data FROM notes`, []interface{}{}
	switch {
	case application != "" && checkout != "":
		query, args = query+` WHERE application = ? AND checkout = ?`, append(args, application, checkout)
	case application != "":
		query, args = query+` WHERE application = ?`, append(args, application)
	}
	rows, err := d.db.Query(query+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := [][]byte{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		notes = append(notes, data)
	}
	return notes, rows.Err()
}

func (d *sqliteDatabase) LoadNote(id string) ([]byte, error) {
	var data []byte
	err := d.db.QueryRow(`SELECT data FROM notes WHERE id = ?`, id).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return data, err
}

func (d *sqliteDatabase) SaveNote(note NoteRecord) error {
	var resolvedAt int64
	if !note.ResolvedAt.IsZero() {
		resolvedAt = note.ResolvedAt.UnixNano()
	}
	_, err := d.db.Exec(`INSERT INTO notes (id, application, checkout, data, created_at, updated_at, resolved_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at, resolved_at = excluded.resolved_at`,
		note.ID, note.Application, note.Checkout, note.Data, note.CreatedAt.UnixNano(), note.UpdatedAt.UnixNano(), resolvedAt)
	return err
}

func (d *sqliteDatabase) DeleteExpiredNotes(openBefore time.Time, resolvedBefore time.Time) (int64, error) {
	result, err := d.db.Exec(`DELETE FROM notes WHERE (resolved_at = 0 AND updated_at < ?) OR (resolved_at > 0 AND resolved_at < ?)`,
		openBefore.UnixNano(), resolvedBefore.UnixNano())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (d *sqliteDatabase) DeleteNote(id string) error {
	_, err := d.db.Exec(`DELETE FROM notes WHERE id = ?`, id)
	return err
}

func (d *sqliteDatabase) Close() error {
	return d.db.Close()
}

// migrateBadger copies the sessions of the Badger database in folder (versions before v2)
// into database, then renames the folder so that it is migrated only once
func migrateBadger(folder string, database Database, log logging.Logger) {
	if _, err := os.Stat(filepath.Join(folder, "MANIFEST")); err != nil {
		return
	}
	db, err := badger.Open(leanBadgerOptions(folder).WithLogger(nil))
	if err != nil {
		log.Errorf("Could not open the database of the previous version (%s) to migrate it: %s", folder, err)
		return
	}
	migrated := 0
	err = db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		prefix := []byte("session/")
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			item := it.Item()
			id := strings.TrimPrefix(string(item.Key()), "session/")
			data, err := item.ValueCopy(nil)
			if err != nil {
				return err
			}
			if err := database.SaveSession(id, data); err != nil {
				return err
			}
			migrated++
		}
		return nil
	})
	db.Close()
	if err != nil {
		log.Errorf("Could not migrate the sessions of %s: %s", folder, err)
		return
	}
	target := fmt.Sprintf("%s.migrated-%s", folder, time.Now().Format("20060102-150405"))
	if err := os.Rename(folder, target); err != nil {
		log.Errorf("Migrated %d sessions, but could not rename %s: %s", migrated, folder, err)
		return
	}
	log.Infof("Migrated %d sessions from %s (kept as %s) to %s", migrated, folder, target, databaseFile)
}

// leanBadgerOptions sizes Badger for what Polo stored in it: a few hundred small session
// records. The memtable must stay above 1/0.15 of the 1 MiB value threshold.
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
