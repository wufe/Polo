package storage

import (
	"fmt"
	"sync"
	"testing"

	"github.com/dgraph-io/badger/v3"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

type memoryDatabase struct{ db *badger.DB }

func (d *memoryDatabase) GetDB() *badger.DB { return d.db }

func newTestStorage(t *testing.T) (*Session, *models.Application, *models.SessionBuilder) {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mutexBuilder := func() utils.RWLocker { return &sync.RWMutex{} }
	logger := logging.Discard()
	conf := models.BuildApplicationConfiguration("app").
		WithRemote("https://example.com/repo.git").
		WithStartCommand("true").
		WithStopCommand("true")
	application, err := models.NewApplicationBuilder(mutexBuilder, logger).Build(conf, "app.yml")
	if err != nil {
		t.Fatal(err)
	}
	builder := models.NewSessionBuilder(mutexBuilder, logger, &models.RootConfiguration{})
	return NewSession(&memoryDatabase{db}, mutexBuilder, logger), application, builder
}

func newTestSession(builder *models.SessionBuilder, application *models.Application, i int, checkout string) *models.Session {
	return builder.Build(&models.Session{
		UUID:        fmt.Sprintf("00000000-0000-0000-0000-%012d", i),
		Application: application,
		Checkout:    checkout,
		CommitID:    fmt.Sprintf("commit-%d", i),
	})
}

// Regression: dead sessions never left memory (C4)
func TestDeadSessionsArePruned(t *testing.T) {
	storage, application, builder := newTestStorage(t)

	alive := newTestSession(builder, application, 0, "main")
	storage.Add(alive)

	total := maxDeadSessions + 50
	var first *models.Session
	for i := 1; i <= total; i++ {
		session := newTestSession(builder, application, i, fmt.Sprintf("feature/%d", i))
		session.LogInfo([]byte("some output"))
		if first == nil {
			first = session
		}
		storage.Add(session)
		session.SetStatus(models.SessionStatusStopped)
		storage.Delete(session)
	}

	if n := len(storage.GetAll()); n != maxDeadSessions+1 {
		t.Fatalf("%d sessions in memory, want %d", n, maxDeadSessions+1)
	}
	if storage.GetByUUID(alive.UUID) == nil {
		t.Fatal("the alive session was pruned")
	}
	if storage.GetByUUID(first.UUID) != nil {
		t.Fatal("the oldest dead session is still there")
	}
	last := fmt.Sprintf("00000000-0000-0000-0000-%012d", total)
	if storage.GetByUUID(last) == nil {
		t.Fatal("the most recent dead session was pruned")
	}

	// The last session of each checkout is still known, without its logs
	tombstone := storage.GetLastByCheckout("app", "feature/1")
	if tombstone != first || tombstone.CommitID != "commit-1" {
		t.Fatalf("last session of feature/1 = %+v", tombstone)
	}
	if logs := tombstone.GetLogs(); len(logs) != 0 {
		t.Fatalf("pruned session kept %d logs", len(logs))
	}
}

func TestFailedSessionsKeepTheirLogsWhilePruned(t *testing.T) {
	storage, application, builder := newTestStorage(t)

	failed := newTestSession(builder, application, 0, "broken")
	failed.LogError([]byte("build failed"))
	storage.Add(failed)
	failed.SetStatus(models.SessionStatusStartFailed)
	storage.Delete(failed)
	storage.AddSessionToCategory(SessionCategoryFailedToStart, failed)

	for i := 1; i <= maxDeadSessions+10; i++ {
		session := newTestSession(builder, application, i, "other")
		storage.Add(session)
		session.SetStatus(models.SessionStatusStopped)
		storage.Delete(session)
	}

	if storage.GetByUUID(failed.UUID) != nil {
		t.Fatal("the failed session should have left the storage")
	}
	if logs := failed.GetLogs(); len(logs) != 1 {
		t.Fatalf("a session listed among the failures lost its logs: %v", logs)
	}
}

func TestFailedSessionListsAreCapped(t *testing.T) {
	storage, application, builder := newTestStorage(t)
	for i := 0; i < maxFailedSessions+20; i++ {
		storage.AddSessionToCategory(SessionCategoryFailedToStart, newTestSession(builder, application, i, "broken"))
	}
	failed := storage.GetSessionsByCategory(SessionCategoryFailedToStart)
	if len(failed) != maxFailedSessions {
		t.Fatalf("%d failed sessions kept", len(failed))
	}
	if failed[len(failed)-1].UUID != fmt.Sprintf("00000000-0000-0000-0000-%012d", maxFailedSessions+19) {
		t.Fatal("the most recent failure was dropped")
	}
}

func TestLoadSessionsDeletesDeadOnes(t *testing.T) {
	storage, application, builder := newTestStorage(t)
	appStorage := NewApplication(&testEnvironment{})
	appStorage.Add(application)

	alive := newTestSession(builder, application, 1, "main")
	dead := newTestSession(builder, application, 2, "old")
	storage.Add(alive)
	storage.Add(dead)
	dead.SetStatus(models.SessionStatusStartFailed)
	storage.Update(dead)

	reloaded := NewSession(storage.database, func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard())
	reloaded.LoadSessions(appStorage, builder)
	if n := len(reloaded.GetAll()); n != 1 {
		t.Fatalf("loaded %d sessions", n)
	}
	err := storage.database.GetDB().View(func(txn *badger.Txn) error {
		_, err := txn.Get([]byte("session/" + dead.UUID))
		return err
	})
	if err != badger.ErrKeyNotFound {
		t.Fatalf("the dead session is still in the database: %v", err)
	}
}

type testEnvironment struct{}

func (e *testEnvironment) IsTest() bool                { return true }
func (e *testEnvironment) IsDev() bool                 { return false }
func (e *testEnvironment) IsDebugRace() bool           { return false }
func (e *testEnvironment) IsDiagnostics() bool         { return false }
func (e *testEnvironment) DevServerURL() string        { return "" }
func (e *testEnvironment) GetExecutableFolder() string { return "" }
