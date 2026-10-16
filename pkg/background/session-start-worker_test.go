package background

import (
	"sync"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v3"
	"github.com/wufe/polo/pkg/background/queues"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
)

type memoryDatabase struct{ db *badger.DB }

func (d *memoryDatabase) GetDB() *badger.DB { return d.db }

func waitForWaiter(t *testing.T, clock *utils.FakeClock) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for clock.Waiters() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the inactivity timer is not waiting on the clock")
		}
		time.Sleep(time.Millisecond)
	}
}

// advance moves the clock one second at a time, letting the timer run between steps
func advance(t *testing.T, clock *utils.FakeClock, seconds int) {
	t.Helper()
	for i := 0; i < seconds; i++ {
		waitForWaiter(t, clock)
		clock.Advance(time.Second)
	}
	waitForWaiter(t, clock)
}

func TestInactiveSessionsAreDestroyed(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mutexBuilder := func() utils.RWLocker { return &sync.RWMutex{} }
	logger := logging.Discard()
	clock := utils.NewFakeClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	conf := models.BuildApplicationConfiguration("app").
		WithRemote("https://example.com/repo.git").
		WithStartCommand("true").
		WithStopCommand("true")
	conf.Recycle.InactivityTimeout = 10
	application, err := models.NewApplicationBuilder(mutexBuilder, logger).Build(conf, "app.yml")
	if err != nil {
		t.Fatal(err)
	}
	session := models.NewSessionBuilder(mutexBuilder, logger, &models.RootConfiguration{}).WithClock(clock).
		Build(&models.Session{UUID: "00000000-0000-0000-0000-000000000001", Application: application, Checkout: "feature"})

	mediator := NewMediator(queues.NewSessionBuild(), queues.NewSessionDestroy(), queues.NewSessionFilesystem(),
		queues.NewSessionCleanup(), queues.NewSessionStart(), queues.NewSessionHealthCheck(),
		queues.NewApplicationInit(), queues.NewApplicationFetch())
	sessionStorage := storage.NewSession(&memoryDatabase{db}, mutexBuilder, logger)
	worker := NewSessionStartWorker(sessionStorage, mediator, logger).WithClock(clock)

	destroyed := make(chan *models.Session, 1)
	go func() {
		input := <-mediator.DestroySession.Chan
		destroyed <- input.Session
	}()

	worker.MarkSessionAsStarted(session)
	if session.GetStatus() != models.SessionStatusStarted || session.GetMaxAge() != 10 {
		t.Fatalf("status %s, age %d", session.GetStatus(), session.GetMaxAge())
	}

	advance(t, clock, 6)
	if age := session.GetMaxAge(); age != 4 {
		t.Fatalf("age after 6s = %d", age)
	}

	// A request pushes the deadline back
	session.MarkAsBeingRequested()
	advance(t, clock, 9)
	select {
	case <-destroyed:
		t.Fatal("destroyed although it was used 9 seconds ago")
	default:
	}
	if age := session.GetMaxAge(); age != 1 {
		t.Fatalf("age 9s after the last request = %d", age)
	}

	for i := 0; i < 3; i++ {
		clock.Advance(time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case s := <-destroyed:
		if s != session {
			t.Fatal("another session was destroyed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the inactive session was not destroyed")
	}
}
