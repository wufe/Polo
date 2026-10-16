// Package events fans application and session events out to subscribers,
// such as the Server-Sent Events stream of the manager.
package events

import (
	"sync"
	"time"
)

// Event is what subscribers receive: enough to know what changed, not the whole state
type Event struct {
	// Type is the application or session event type (session_build, healthcheck_succeeded, ...)
	Type string `json:"type"`
	// Kind is "application" or "session"
	Kind        string    `json:"kind"`
	Application string    `json:"application,omitempty"`
	Session     string    `json:"session,omitempty"`
	Checkout    string    `json:"checkout,omitempty"`
	Status      string    `json:"status,omitempty"`
	At          time.Time `json:"at"`
}

// Hub delivers every published event to every subscriber. A subscriber that falls
// behind loses events (Publish never blocks): it is meant to refetch, not to replay.
type Hub struct {
	mutex       sync.Mutex
	subscribers map[chan Event]struct{}
	closed      bool
}

func NewHub() *Hub {
	return &Hub{subscribers: map[chan Event]struct{}{}}
}

// Subscribe returns a channel of events and the function ending the subscription.
// The channel is closed when the subscription ends or the hub is closed.
func (h *Hub) Subscribe(buffer int) (<-chan Event, func()) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	ch := make(chan Event, buffer)
	if h.closed {
		close(ch)
		return ch, func() {}
	}
	h.subscribers[ch] = struct{}{}
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mutex.Lock()
			defer h.mutex.Unlock()
			if _, ok := h.subscribers[ch]; ok {
				delete(h.subscribers, ch)
				close(ch)
			}
		})
	}
}

// Publish sends e to every subscriber with room for it
func (h *Hub) Publish(e Event) {
	if h == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for ch := range h.subscribers {
		select {
		case ch <- e:
		default:
		}
	}
}

// Close ends every subscription
func (h *Hub) Close() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.closed = true
	for ch := range h.subscribers {
		close(ch)
		delete(h.subscribers, ch)
	}
}

// Subscribers returns how many subscriptions are open
func (h *Hub) Subscribers() int {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return len(h.subscribers)
}
