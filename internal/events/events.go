// Package events is the in-process event stream behind live job progress,
// logs and approvals. Clients reconnect with the last id they saw and get
// what they missed, or a "reset" if that is too old.
package events

import (
	"sync"
	"time"
)

// Event is one change.
type Event struct {
	ID      uint64    `json:"id"`
	Time    time.Time `json:"time"`
	Type    string    `json:"type"` // run, log, telemetry, progress, approval, activity, project, packs, reset
	Project string    `json:"project,omitempty"`
	Run     string    `json:"run,omitempty"`
	Data    any       `json:"data,omitempty"`
}

const (
	ringSize  = 2048
	queueSize = 512
)

// Hub fans events out to subscribers.
type Hub struct {
	mu    sync.Mutex
	ring  []Event
	next  uint64
	subs  map[*Subscription]struct{}
	epoch uint64
}

// NewHub returns an empty hub. Ids start from the current time so that a
// client reconnecting to a restarted server is told to reload.
func NewHub() *Hub {
	start := uint64(time.Now().UnixMilli()) * 1000
	return &Hub{next: start, epoch: start, subs: map[*Subscription]struct{}{}}
}

// Subscription receives events; C is closed when the subscriber falls too far
// behind or cancels.
type Subscription struct {
	C      chan Event
	hub    *Hub
	closed bool
}

// Publish adds an event and returns its id.
func (h *Hub) Publish(e Event) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next++
	e.ID = h.next
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	h.ring = append(h.ring, e)
	if len(h.ring) > ringSize {
		h.ring = h.ring[len(h.ring)-ringSize:]
	}
	for s := range h.subs {
		select {
		case s.C <- e:
		default:
			s.close()
		}
	}
	return e.ID
}

// Subscribe starts a subscription and returns the events after since. When
// since is non-zero but no longer held, the backlog is a single "reset" event.
func (h *Hub) Subscribe(since uint64) (*Subscription, []Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &Subscription{C: make(chan Event, queueSize), hub: h}
	h.subs[s] = struct{}{}
	var backlog []Event
	if since != 0 {
		oldest := h.next + 1
		if len(h.ring) > 0 {
			oldest = h.ring[0].ID
		}
		if since > h.next || since < h.epoch || (since+1 < oldest) {
			backlog = []Event{{ID: h.next, Time: time.Now().UTC(), Type: "reset"}}
		} else {
			for _, e := range h.ring {
				if e.ID > since {
					backlog = append(backlog, e)
				}
			}
		}
	}
	return s, backlog
}

// Last is the id of the newest event.
func (h *Hub) Last() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.next
}

func (s *Subscription) close() {
	if !s.closed {
		s.closed = true
		delete(s.hub.subs, s)
		close(s.C)
	}
}

// Cancel ends the subscription.
func (s *Subscription) Cancel() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.close()
}
