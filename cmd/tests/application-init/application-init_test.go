//go:build !windows

package application_init

import (
	"testing"

	"github.com/wufe/polo/internal/polotest"
	"github.com/wufe/polo/internal/tests"
	"github.com/wufe/polo/internal/tests/events_assertions"
	"github.com/wufe/polo/pkg/models"
)

func Test_ApplicationInit(t *testing.T) {
	// A local repository: the test used to clone github.com/wufe/polo-testserver
	repo := polotest.NewRepository(t, map[string]string{"README.md": "test\n"})

	di := tests.Fixture(nil, models.BuildApplicationConfiguration("Test_ApplicationInit").
		WithRemote(repo.Path))
	applications := di.GetApplications()
	firstApplicationBus := applications[0].GetEventBus()

	events_assertions.AssertApplicationGetsInitializedAndFetched(firstApplicationBus.GetChan(), t)
}
