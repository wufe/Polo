package services

import (
	"sync"
)

// Health answers the probes of an orchestrator (Kubernetes): Polo is alive as soon as it
// serves requests, and ready once its applications and sessions are loaded, until it shuts down
type Health struct {
	mutex  sync.RWMutex
	ready  bool
	reason string
}

func NewHealth() *Health {
	return &Health{reason: "starting"}
}

func (h *Health) SetReady() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.ready, h.reason = true, ""
}

func (h *Health) SetNotReady(reason string) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.ready, h.reason = false, reason
}

// Ready tells whether Polo is ready, and why not
func (h *Health) Ready() (bool, string) {
	h.mutex.RLock()
	defer h.mutex.RUnlock()
	return h.ready, h.reason
}
