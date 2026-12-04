package upstream

import (
	"sync"
	"time"
)

// State is the last known condition of an upstream.
type State string

const (
	StateUnknown  State = "unknown"
	StateOK       State = "ok"
	StateDegraded State = "degraded"
)

// HealthSnapshot is a point-in-time copy of a client's health.
type HealthSnapshot struct {
	State     State     `json:"state"`
	LastError string    `json:"last_error,omitempty"`
	Since     time.Time `json:"since,omitzero"`
}

// Health tracks state from real calls only; there is no active probing.
type Health struct {
	mu   sync.Mutex
	snap HealthSnapshot
}

func newHealth() *Health { return &Health{snap: HealthSnapshot{State: StateUnknown}} }

func (h *Health) record(kind error, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	next := HealthSnapshot{State: StateOK}
	if kind != nil {
		next = HealthSnapshot{State: StateDegraded, LastError: kind.Error()}
	}
	if next.State != h.snap.State || next.LastError != h.snap.LastError {
		next.Since = now
		h.snap = next
	}
}

// Snapshot returns the current health.
func (h *Health) Snapshot() HealthSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap
}
