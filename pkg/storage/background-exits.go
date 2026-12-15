package storage

import (
	"encoding/json"
	"time"

	"github.com/wufe/polo/pkg/models"
)

// BackgroundExits keeps in the database how the commands left running for the sessions ended
// when they went wrong, with their last lines (see models.BackgroundExit)
type BackgroundExits struct {
	database Database
}

func NewBackgroundExits(database Database) *BackgroundExits {
	return &BackgroundExits{database: database}
}

func (b *BackgroundExits) Save(exit *models.BackgroundExit) error {
	data, err := json.Marshal(exit)
	if err != nil {
		return err
	}
	return b.database.SaveBackgroundExit(BackgroundExitRecord{
		ID: exit.ID, Application: exit.Application, Session: exit.Session, At: exit.At, ExpiresAt: exit.ExpiresAt, Data: data,
	})
}

// List returns those of an application (of one of its sessions when session is not empty),
// newest first, at most limit of them
func (b *BackgroundExits) List(application string, session string, limit int) ([]*models.BackgroundExit, error) {
	stored, err := b.database.LoadBackgroundExits(application, session, limit)
	if err != nil {
		return nil, err
	}
	exits := make([]*models.BackgroundExit, 0, len(stored))
	for _, data := range stored {
		exit := &models.BackgroundExit{}
		if err := json.Unmarshal(data, exit); err != nil {
			return nil, err
		}
		exits = append(exits, exit)
	}
	return exits, nil
}

// Get returns one, nil when there is none
func (b *BackgroundExits) Get(id string) (*models.BackgroundExit, error) {
	data, err := b.database.LoadBackgroundExit(id)
	if err != nil || data == nil {
		return nil, err
	}
	exit := &models.BackgroundExit{}
	if err := json.Unmarshal(data, exit); err != nil {
		return nil, err
	}
	return exit, nil
}

// Expire removes those expired at now, and returns how many
func (b *BackgroundExits) Expire(now time.Time) (int64, error) {
	return b.database.DeleteExpiredBackgroundExits(now)
}
