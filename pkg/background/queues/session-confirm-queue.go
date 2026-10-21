package queues

import "github.com/wufe/polo/pkg/models"

// SessionConfirmQueue receives the held sessions a builder switched to (recycle.replace: confirm)
type SessionConfirmQueue struct {
	Chan chan *models.Session
}

func NewSessionConfirm() SessionConfirmQueue {
	return SessionConfirmQueue{
		Chan: make(chan *models.Session),
	}
}

func (q *SessionConfirmQueue) Enqueue(session *models.Session) {
	q.Chan <- session
}
