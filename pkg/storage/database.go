package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v3"
	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/logging"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Database persists the alive sessions, so that a restarted Polo resumes them, the
// review notes left on them, the users who sign in with a password and Polo's keys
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
	// LoadUsers returns every user, by name
	LoadUsers() ([]UserRecord, error)
	// SaveUser creates or replaces a user (by its ID): ErrNameTaken when another has its name
	SaveUser(user UserRecord) error
	DeleteUser(id string) error
	// LoadKey returns one of Polo's keys, nil when there is none
	LoadKey(name string) ([]byte, error)
	SaveKey(name string, value []byte) error
	// EnsureKey returns the key of that name, storing value as that key first if there is none
	// (two that ask at once get the same)
	EnsureKey(name string, value []byte) ([]byte, error)
	Close() error
}

// UserRecord is a user who signs in with a password, as the database keeps it
type UserRecord struct {
	ID string
	// Name is what they sign in with: unique, without regard to case
	Name string
	// PasswordHash is argon2id in the PHC format; empty, the user has no password (yet)
	PasswordHash string
	// Role is admin, builder or viewer
	Role string
	// Stamp signs the user's sign-in cookies: a new one signs them out everywhere
	Stamp     string
	Disabled  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ErrNameTaken is a user saved with the name of another
var ErrNameTaken = errors.New("another user has that name")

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
	database, found, err := openSQLite(fileDSN(folder))
	if err != nil {
		log.Panicf("Error while opening database: %s", err.Error())
	}
	if found > len(migrations) {
		log.Warnf("%s has the schema of a later Polo (version %d, this one knows %d): what that one added is left as it is", databaseFile, found, len(migrations))
	} else if found < len(migrations) {
		log.Debugf("%s: schema migrated from version %d to %d", databaseFile, found, len(migrations))
	}
	migrateBadger(filepath.Join(folder, "db"), database, log)
	return database
}

// OpenDB opens the database of the Polo of folder for the commands (polo users): Polo must have
// made it already, and the sessions of a Badger database are left for Polo to migrate
func OpenDB(folder string) (Database, error) {
	if _, err := os.Stat(filepath.Join(folder, databaseFile)); err != nil {
		return nil, fmt.Errorf("no %s in %s: start Polo there once, or name its folder with --folder", databaseFile, folder)
	}
	database, _, err := openSQLite(fileDSN(folder))
	if err != nil {
		return nil, err
	}
	return database, nil
}

// fileDSN is the database of folder; Polo and the commands may write it at once (WAL, and up
// to 5 seconds of waiting)
func fileDSN(folder string) string {
	return "file:" + filepath.Join(folder, databaseFile) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
}

// NewMemoryDB returns a database living in memory only (tests use it)
func NewMemoryDB() Database {
	database, _, err := openSQLite("file:" + uuid.NewString() + "?mode=memory&cache=shared")
	if err != nil {
		panic(err)
	}
	return database
}

// openSQLite opens the database and brings its schema to the last version; it returns the
// version the database had
func openSQLite(dsn string) (*sqliteDatabase, int, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, 0, err
	}
	// One connection: writes are rare and small, and an in-memory database lives in it
	db.SetMaxOpenConns(1)
	found, err := migrate(db)
	if err != nil {
		db.Close()
		return nil, found, err
	}
	return &sqliteDatabase{db: db}, found, nil
}

// migrations are the versions of the schema, in order: a database is at the version of the last
// one it got (PRAGMA user_version), and gets the ones after it when it opens. Add new ones at the
// end, and never change one a release has run
var migrations = []string{
	// 1: the sessions, and the review notes by application and checkout; the times are Unix
	// nanoseconds (resolved_at is 0 while the note is open). The databases made before the schema
	// had versions have them already
	`CREATE TABLE IF NOT EXISTS sessions (
		uuid TEXT PRIMARY KEY,
		data BLOB NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS notes (
		id TEXT PRIMARY KEY,
		application TEXT NOT NULL,
		checkout TEXT NOT NULL,
		data BLOB NOT NULL,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		resolved_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS notes_by_checkout ON notes (application, checkout)`,
	// 2: the users who sign in with a password (the times are Unix nanoseconds), and Polo's keys
	`CREATE TABLE users (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE COLLATE NOCASE,
		password_hash TEXT NOT NULL DEFAULT '',
		role TEXT NOT NULL,
		stamp TEXT NOT NULL,
		disabled INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE keys (
		name TEXT PRIMARY KEY,
		value BLOB NOT NULL,
		created_at INTEGER NOT NULL
	)`,
}

// migrate runs the migrations the database has not had, each with its version in a transaction
// of its own; it returns the version the database had
func migrate(db *sql.DB) (int, error) {
	var found int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&found); err != nil {
		return 0, err
	}
	for version := found; version < len(migrations); version++ {
		tx, err := db.Begin()
		if err != nil {
			return found, err
		}
		_, err = tx.Exec(migrations[version])
		if err == nil {
			// A pragma takes no parameters
			_, err = tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version+1))
		}
		if err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
		if err != nil {
			return found, fmt.Errorf("migration %d of %s: %w", version+1, databaseFile, err)
		}
	}
	return found, nil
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

func (d *sqliteDatabase) LoadUsers() ([]UserRecord, error) {
	rows, err := d.db.Query(`SELECT id, name, password_hash, role, stamp, disabled, created_at, updated_at FROM users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []UserRecord{}
	for rows.Next() {
		var user UserRecord
		var createdAt, updatedAt int64
		if err := rows.Scan(&user.ID, &user.Name, &user.PasswordHash, &user.Role, &user.Stamp, &user.Disabled, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		user.CreatedAt, user.UpdatedAt = time.Unix(0, createdAt), time.Unix(0, updatedAt)
		users = append(users, user)
	}
	return users, rows.Err()
}

func (d *sqliteDatabase) SaveUser(user UserRecord) error {
	_, err := d.db.Exec(`INSERT INTO users (id, name, password_hash, role, stamp, disabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, password_hash = excluded.password_hash, role = excluded.role,
		stamp = excluded.stamp, disabled = excluded.disabled, updated_at = excluded.updated_at`,
		user.ID, user.Name, user.PasswordHash, user.Role, user.Stamp, user.Disabled, user.CreatedAt.UnixNano(), user.UpdatedAt.UnixNano())
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		// The ID updates: only the name is left to be unique
		return ErrNameTaken
	}
	return err
}

func (d *sqliteDatabase) DeleteUser(id string) error {
	_, err := d.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

func (d *sqliteDatabase) LoadKey(name string) ([]byte, error) {
	var value []byte
	err := d.db.QueryRow(`SELECT value FROM keys WHERE name = ?`, name).Scan(&value)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return value, err
}

func (d *sqliteDatabase) SaveKey(name string, value []byte) error {
	_, err := d.db.Exec(`INSERT INTO keys (name, value, created_at) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET value = excluded.value, created_at = excluded.created_at`,
		name, value, time.Now().UnixNano())
	return err
}

func (d *sqliteDatabase) EnsureKey(name string, value []byte) ([]byte, error) {
	if _, err := d.db.Exec(`INSERT INTO keys (name, value, created_at) VALUES (?, ?, ?) ON CONFLICT(name) DO NOTHING`,
		name, value, time.Now().UnixNano()); err != nil {
		return nil, err
	}
	return d.LoadKey(name)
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
