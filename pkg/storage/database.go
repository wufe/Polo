package storage

import (
	"database/sql"
	"encoding/json"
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
	// DeleteNote removes a note, and its images
	DeleteNote(id string) error
	// SaveNoteImages keeps the images of a note; LoadNoteImage returns one of them, nil when
	// the note has no such image
	SaveNoteImages(images []NoteImageRecord) error
	LoadNoteImage(noteID string, id string) (*NoteImageRecord, error)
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
	// TouchUser records the last request of a user
	TouchUser(id string, at time.Time) error
	// LoadSignIns returns the browsers signed in; SaveSignIn adds one, TouchSignIn records its
	// last request, DeleteSignIns removes some (all of them without IDs), DeleteExpiredSignIns
	// those expired before a time
	LoadSignIns() ([]SignInRecord, error)
	SaveSignIn(signIn SignInRecord) error
	TouchSignIn(id string, at time.Time) error
	DeleteSignIns(ids ...string) error
	DeleteExpiredSignIns(before time.Time) error
	// LoadAPIKeys returns the API keys of a user, newest first; LoadAPIKey the one with that
	// hash, nil when there is none
	LoadAPIKeys(userID string) ([]APIKeyRecord, error)
	LoadAPIKey(hash []byte) (*APIKeyRecord, error)
	SaveAPIKey(key APIKeyRecord) error
	// TouchAPIKey records a use of a key
	TouchAPIKey(id string, at time.Time) error
	// DeleteAPIKeys removes keys of a user: those IDs, or all of them without IDs
	DeleteAPIKeys(userID string, ids ...string) error
	// SaveBackgroundExit keeps how a background process of a session ended, with its last lines;
	// LoadBackgroundExits returns those of an application (of one of its sessions too, when
	// session is not empty), newest first, at most limit of them, as the JSON they were saved as;
	// LoadBackgroundExit returns one, nil when there is none; DeleteExpiredBackgroundExits removes
	// those that expired before a time, and returns how many
	SaveBackgroundExit(exit BackgroundExitRecord) error
	LoadBackgroundExits(application string, session string, limit int) ([][]byte, error)
	LoadBackgroundExit(id string) ([]byte, error)
	DeleteExpiredBackgroundExits(before time.Time) (int64, error)
	Close() error
}

// BackgroundExitRecord is the end of a background process as the database keeps it: the JSON of
// the models.BackgroundExit, and what it is found and expired by
type BackgroundExitRecord struct {
	ID          string
	Application string
	Session     string
	At          time.Time
	ExpiresAt   time.Time
	Data        []byte
}

// APIKeyRecord is an API key as the database keeps it: its hash, and the key sealed (never in
// the clear)
type APIKeyRecord struct {
	ID     string
	UserID string
	Name   string
	Hash   []byte
	// Sealed is the key, encrypted with a key of Polo's: empty for the keys made before Polo kept it
	Sealed []byte
	// Prefix is the beginning of the key, to tell keys apart in a list (polo_AbCd…)
	Prefix       string
	Capabilities []string
	// Applications are the applications it may act on: all of them when empty
	Applications []string
	CreatedAt    time.Time
	// LastUsedAt and ExpiresAt are zero for never
	LastUsedAt time.Time
	ExpiresAt  time.Time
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
	// LastSeenAt is their last request with a cookie (zero: never), written by TouchUser only
	LastSeenAt time.Time
	// TemporaryPassword: an admin chose it, they choose another at their next sign-in
	TemporaryPassword bool
	// DisabledAt is when they were disabled (zero while they are not)
	DisabledAt time.Time
	// CreatedBy is the name of the admin who added them ("" when Polo or a command did)
	CreatedBy string
	// PasswordChangedAt is when their password was set last (zero: before v2 kept it)
	PasswordChangedAt time.Time
}

// SignInRecord is a browser signed in: its cookie names it, and is good while the record is
// there and its stamp is the one of its credential
type SignInRecord struct {
	ID         string
	Who        string
	Stamp      string
	UserAgent  string
	Address    string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// ErrNameTaken is a user saved with the name of another
var ErrNameTaken = errors.New("another user has that name")

// NoteImageRecord is an image of a note (or of one of its replies): its bytes, as sent
type NoteImageRecord struct {
	ID        string
	NoteID    string
	Type      string
	Data      []byte
	CreatedAt time.Time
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
	// 3: the API keys of the users (the hash of the key, never the key; capabilities and
	// applications as JSON lists, empty applications: all of them; 0: never used, never expires)
	`CREATE TABLE api_keys (
		id TEXT PRIMARY KEY,
		user_id TEXT NOT NULL,
		name TEXT NOT NULL,
		hash BLOB NOT NULL UNIQUE,
		prefix TEXT NOT NULL,
		capabilities TEXT NOT NULL,
		applications TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0,
		expires_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX api_keys_by_user ON api_keys (user_id)`,
	// 4: the browsers signed in (a cookie each: who as its credential, the stamp it was signed
	// with), and what the administration shows of the users
	`CREATE TABLE sign_ins (
		id TEXT PRIMARY KEY,
		who TEXT NOT NULL,
		stamp TEXT NOT NULL,
		user_agent TEXT NOT NULL DEFAULT '',
		address TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		last_seen_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE INDEX sign_ins_by_who ON sign_ins (who);
	ALTER TABLE users ADD COLUMN last_seen_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE users ADD COLUMN temporary_password INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE users ADD COLUMN disabled_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE users ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
	ALTER TABLE users ADD COLUMN password_changed_at INTEGER NOT NULL DEFAULT 0`,
	// 5: the API key itself, sealed, so that its user may see it again (empty for the keys made
	// before: their hash only)
	`ALTER TABLE api_keys ADD COLUMN sealed BLOB NOT NULL DEFAULT X''`,
	// 6: the images pasted in the notes and their replies, apart from the notes (the JSON of a
	// note lists them): they go with their note
	`CREATE TABLE note_images (
		id TEXT PRIMARY KEY,
		note_id TEXT NOT NULL,
		type TEXT NOT NULL,
		data BLOB NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX note_images_by_note ON note_images (note_id)`,
	// 7: how the commands left running for the sessions (fire_and_forget) ended when they went
	// wrong, with their last lines (the JSON of a models.BackgroundExit), until they expire
	`CREATE TABLE background_exits (
		id TEXT PRIMARY KEY,
		application TEXT NOT NULL,
		session TEXT NOT NULL,
		data BLOB NOT NULL,
		at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE INDEX background_exits_by_application ON background_exits (application, at);
	CREATE INDEX background_exits_by_expiry ON background_exits (expires_at)`,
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
	removed, err := result.RowsAffected()
	if err != nil || removed == 0 {
		return removed, err
	}
	// Their images
	_, err = d.db.Exec(`DELETE FROM note_images WHERE note_id NOT IN (SELECT id FROM notes)`)
	return removed, err
}

func (d *sqliteDatabase) SaveBackgroundExit(exit BackgroundExitRecord) error {
	_, err := d.db.Exec(`INSERT INTO background_exits (id, application, session, data, at, expires_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data, expires_at = excluded.expires_at`,
		exit.ID, exit.Application, exit.Session, exit.Data, exit.At.UnixNano(), exit.ExpiresAt.UnixNano())
	return err
}

func (d *sqliteDatabase) LoadBackgroundExits(application string, session string, limit int) ([][]byte, error) {
	query, args := `SELECT data FROM background_exits WHERE application = ?`, []interface{}{application}
	if session != "" {
		query, args = query+` AND session = ?`, append(args, session)
	}
	rows, err := d.db.Query(query+` ORDER BY at DESC, rowid DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	exits := [][]byte{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		exits = append(exits, data)
	}
	return exits, rows.Err()
}

func (d *sqliteDatabase) LoadBackgroundExit(id string) ([]byte, error) {
	var data []byte
	err := d.db.QueryRow(`SELECT data FROM background_exits WHERE id = ?`, id).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return data, err
}

func (d *sqliteDatabase) DeleteExpiredBackgroundExits(before time.Time) (int64, error) {
	result, err := d.db.Exec(`DELETE FROM background_exits WHERE expires_at < ?`, before.UnixNano())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (d *sqliteDatabase) DeleteNote(id string) error {
	if _, err := d.db.Exec(`DELETE FROM notes WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := d.db.Exec(`DELETE FROM note_images WHERE note_id = ?`, id)
	return err
}

func (d *sqliteDatabase) SaveNoteImages(images []NoteImageRecord) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	for _, image := range images {
		if _, err := tx.Exec(`INSERT INTO note_images (id, note_id, type, data, created_at) VALUES (?, ?, ?, ?, ?)`,
			image.ID, image.NoteID, image.Type, image.Data, image.CreatedAt.UnixNano()); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *sqliteDatabase) LoadNoteImage(noteID string, id string) (*NoteImageRecord, error) {
	image := NoteImageRecord{ID: id, NoteID: noteID}
	var createdAt int64
	err := d.db.QueryRow(`SELECT type, data, created_at FROM note_images WHERE note_id = ? AND id = ?`, noteID, id).Scan(&image.Type, &image.Data, &createdAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	image.CreatedAt = time.Unix(0, createdAt)
	return &image, err
}

func (d *sqliteDatabase) LoadUsers() ([]UserRecord, error) {
	rows, err := d.db.Query(`SELECT id, name, password_hash, role, stamp, disabled, created_at, updated_at,
		last_seen_at, temporary_password, disabled_at, created_by, password_changed_at FROM users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []UserRecord{}
	for rows.Next() {
		var user UserRecord
		var createdAt, updatedAt, lastSeenAt, disabledAt, passwordChangedAt int64
		if err := rows.Scan(&user.ID, &user.Name, &user.PasswordHash, &user.Role, &user.Stamp, &user.Disabled, &createdAt, &updatedAt,
			&lastSeenAt, &user.TemporaryPassword, &disabledAt, &user.CreatedBy, &passwordChangedAt); err != nil {
			return nil, err
		}
		user.CreatedAt, user.UpdatedAt = time.Unix(0, createdAt), time.Unix(0, updatedAt)
		user.LastSeenAt, user.DisabledAt, user.PasswordChangedAt = unixOrZero(lastSeenAt), unixOrZero(disabledAt), unixOrZero(passwordChangedAt)
		users = append(users, user)
	}
	return users, rows.Err()
}

func (d *sqliteDatabase) SaveUser(user UserRecord) error {
	_, err := d.db.Exec(`INSERT INTO users (id, name, password_hash, role, stamp, disabled, created_at, updated_at,
		temporary_password, disabled_at, created_by, password_changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, password_hash = excluded.password_hash, role = excluded.role,
		stamp = excluded.stamp, disabled = excluded.disabled, updated_at = excluded.updated_at,
		temporary_password = excluded.temporary_password, disabled_at = excluded.disabled_at,
		password_changed_at = excluded.password_changed_at`,
		user.ID, user.Name, user.PasswordHash, user.Role, user.Stamp, user.Disabled, user.CreatedAt.UnixNano(), user.UpdatedAt.UnixNano(),
		user.TemporaryPassword, zeroOrUnix(user.DisabledAt), user.CreatedBy, zeroOrUnix(user.PasswordChangedAt))
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		// The ID updates: only the name is left to be unique
		return ErrNameTaken
	}
	return err
}

func (d *sqliteDatabase) TouchUser(id string, at time.Time) error {
	_, err := d.db.Exec(`UPDATE users SET last_seen_at = ? WHERE id = ? AND last_seen_at < ?`, at.UnixNano(), id, at.UnixNano())
	return err
}

func (d *sqliteDatabase) LoadSignIns() ([]SignInRecord, error) {
	rows, err := d.db.Query(`SELECT id, who, stamp, user_agent, address, created_at, last_seen_at, expires_at FROM sign_ins ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	signIns := []SignInRecord{}
	for rows.Next() {
		var signIn SignInRecord
		var createdAt, lastSeenAt, expiresAt int64
		if err := rows.Scan(&signIn.ID, &signIn.Who, &signIn.Stamp, &signIn.UserAgent, &signIn.Address, &createdAt, &lastSeenAt, &expiresAt); err != nil {
			return nil, err
		}
		signIn.CreatedAt, signIn.LastSeenAt, signIn.ExpiresAt = time.Unix(0, createdAt), time.Unix(0, lastSeenAt), time.Unix(0, expiresAt)
		signIns = append(signIns, signIn)
	}
	return signIns, rows.Err()
}

func (d *sqliteDatabase) SaveSignIn(signIn SignInRecord) error {
	_, err := d.db.Exec(`INSERT INTO sign_ins (id, who, stamp, user_agent, address, created_at, last_seen_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		signIn.ID, signIn.Who, signIn.Stamp, signIn.UserAgent, signIn.Address, signIn.CreatedAt.UnixNano(), signIn.LastSeenAt.UnixNano(), signIn.ExpiresAt.UnixNano())
	return err
}

func (d *sqliteDatabase) TouchSignIn(id string, at time.Time) error {
	_, err := d.db.Exec(`UPDATE sign_ins SET last_seen_at = ? WHERE id = ?`, at.UnixNano(), id)
	return err
}

func (d *sqliteDatabase) DeleteSignIns(ids ...string) error {
	if len(ids) == 0 {
		_, err := d.db.Exec(`DELETE FROM sign_ins`)
		return err
	}
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	_, err := d.db.Exec(`DELETE FROM sign_ins WHERE id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	return err
}

func (d *sqliteDatabase) DeleteExpiredSignIns(before time.Time) error {
	_, err := d.db.Exec(`DELETE FROM sign_ins WHERE expires_at < ?`, before.UnixNano())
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

func (d *sqliteDatabase) LoadAPIKeys(userID string) ([]APIKeyRecord, error) {
	return d.queryAPIKeys(`WHERE user_id = ? ORDER BY created_at DESC`, userID)
}

func (d *sqliteDatabase) LoadAPIKey(hash []byte) (*APIKeyRecord, error) {
	keys, err := d.queryAPIKeys(`WHERE hash = ?`, hash)
	if err != nil || len(keys) == 0 {
		return nil, err
	}
	return &keys[0], nil
}

func (d *sqliteDatabase) queryAPIKeys(where string, args ...interface{}) ([]APIKeyRecord, error) {
	rows, err := d.db.Query(`SELECT id, user_id, name, hash, sealed, prefix, capabilities, applications, created_at, last_used_at, expires_at FROM api_keys `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []APIKeyRecord{}
	for rows.Next() {
		var key APIKeyRecord
		var capabilities, applications string
		var createdAt, lastUsedAt, expiresAt int64
		if err := rows.Scan(&key.ID, &key.UserID, &key.Name, &key.Hash, &key.Sealed, &key.Prefix, &capabilities, &applications, &createdAt, &lastUsedAt, &expiresAt); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(capabilities), &key.Capabilities)
		json.Unmarshal([]byte(applications), &key.Applications)
		key.CreatedAt = time.Unix(0, createdAt)
		key.LastUsedAt, key.ExpiresAt = unixOrZero(lastUsedAt), unixOrZero(expiresAt)
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func unixOrZero(nanoseconds int64) time.Time {
	if nanoseconds == 0 {
		return time.Time{}
	}
	return time.Unix(0, nanoseconds)
}

func zeroOrUnix(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixNano()
}

func (d *sqliteDatabase) SaveAPIKey(key APIKeyRecord) error {
	capabilities, _ := json.Marshal(nonNil(key.Capabilities))
	applications, _ := json.Marshal(nonNil(key.Applications))
	_, err := d.db.Exec(`INSERT INTO api_keys (id, user_id, name, hash, sealed, prefix, capabilities, applications, created_at, last_used_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, capabilities = excluded.capabilities, applications = excluded.applications, expires_at = excluded.expires_at`,
		key.ID, key.UserID, key.Name, key.Hash, nonNilBytes(key.Sealed), key.Prefix, string(capabilities), string(applications), key.CreatedAt.UnixNano(), zeroOrUnix(key.LastUsedAt), zeroOrUnix(key.ExpiresAt))
	return err
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// nonNilBytes is a blob for a NOT NULL column: nil is written NULL
func nonNilBytes(value []byte) []byte {
	if value == nil {
		return []byte{}
	}
	return value
}

func (d *sqliteDatabase) TouchAPIKey(id string, at time.Time) error {
	_, err := d.db.Exec(`UPDATE api_keys SET last_used_at = ? WHERE id = ?`, at.UnixNano(), id)
	return err
}

func (d *sqliteDatabase) DeleteAPIKeys(userID string, ids ...string) error {
	if len(ids) == 0 {
		_, err := d.db.Exec(`DELETE FROM api_keys WHERE user_id = ?`, userID)
		return err
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []interface{}{userID}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := d.db.Exec(`DELETE FROM api_keys WHERE user_id = ? AND id IN (`+placeholders+`)`, args...)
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
