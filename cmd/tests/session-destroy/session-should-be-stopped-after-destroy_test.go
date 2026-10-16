package session_destroy

import (
	"testing"
	"time"

	"github.com/wufe/polo/internal/tests"
	"github.com/wufe/polo/internal/tests/events_assertions"
	"github.com/wufe/polo/internal/tests/execution_fixture"
	"github.com/wufe/polo/internal/tests/net_fixture"
	"github.com/wufe/polo/internal/tests/versioning_fixture"
	"github.com/wufe/polo/pkg/models"
)

// The session gets built
// the healthcheck succeeds and the session becomes available
// the session gets destroyed
// the stop commands get executed and the session ends up stopped
func Test_SessionShouldBeStoppedAfterDestroy(t *testing.T) {

	// Create the HTTP server and start it
	httpServer := net_fixture.NewHTTPServerFixture()
	port, tearDown := httpServer.Setup()
	defer tearDown()

	// Create port retriever to set up HTTP server port
	portRetriever := net_fixture.NewPortRetrieverFixture()
	portRetriever.SetFreePort(port)

	fetcher := versioning_fixture.NewRepositoryFetcher()

	// Creating the branch
	branch := fetcher.NewBranch("main")

	// Creating the first commit
	firstCommit := fetcher.NewCommit("First commit")
	fetcher.AddCommitToBranch(firstCommit, branch)

	// Setup the application
	di := tests.Fixture(&tests.InjectableServices{
		RepositoryFetcher: fetcher,
		GitClient:         versioning_fixture.NewGitClient(),
		CommandRunner:     execution_fixture.NewCommandRunnerFixture(),
		PortRetriever:     portRetriever,
	}, models.BuildApplicationConfiguration("Test_SessionShouldBeStoppedAfterDestroy").
		WithRemote("FakeRemote").
		WithStartCommand("valid-command.exe").
		WithStopCommand("valid-command.exe").
		WithStartupRetries(3).
		WithHealthcheckRetryInterval(1).
		SetAsDefault(true).
		WithBranch(
			models.BuildBranchConfigurationMatch("main").
				SetWatch(false).
				SetMain(false),
		),
	)

	// Get events channel
	applications := di.GetApplications()
	firstApplication := applications[0]
	firstApplicationChan := firstApplication.GetEventBus().GetChan()

	// Assert application is being loaded
	events_assertions.AssertApplicationGetsInitializedAndFetched(firstApplicationChan, t)

	// Request new session to be built
	requestService := di.GetRequestService()
	sessionBuildResult, err := requestService.NewSession(branch.Name, firstApplication.GetConfiguration().Name, false)
	if err != nil {
		t.Fatal(err.Error())
	}

	// Get session events channel
	session := sessionBuildResult.Session
	sessionChan := session.GetEventBus().GetChan()

	// Assert session gets built and becomes available
	events_assertions.AssertSessionGetsBuiltAndGetsAvailable(sessionChan, t)

	if session.Port != port {
		t.Errorf("expected session port to be %d, got %d", port, session.Port)
	}

	if len(session.GetLogs()) == 0 {
		t.Error("expected the session build to produce logs")
	}

	// Destroy the session
	di.GetMediator().DestroySession.Enqueue(session, nil)

	// Assert the session gets stopped and is no longer alive
	waitForSessionStatus(t, session, models.SessionStatusStopped, 5*time.Second)

	if session.IsAlive() {
		t.Error("expected the destroyed session not to be alive")
	}
}

func waitForSessionStatus(t *testing.T, session *models.Session, status models.SessionStatus, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if session.GetStatus() == status {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for session status %q, current status: %q", status, session.GetStatus())
}
