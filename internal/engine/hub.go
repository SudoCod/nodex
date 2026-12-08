package engine

import (
	"sync"
	"time"
)

// Message is a live update pushed to dashboard clients.
type Message struct {
	Type      string    `json:"type"` // "scan_started", "scan_complete", "scan_error", or a store event kind
	NetworkID int64     `json:"network_id,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	Line      *Line     `json:"line,omitempty"` // for Type "activity"
	At        time.Time `json:"at"`
}

// Hub fans messages out to subscribers. Slow subscribers miss messages
// rather than blocking the engine.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Message]struct{}
}

// NewHub creates an empty hub.
func NewHub() *Hub { return &Hub{subs: map[chan Message]struct{}{}} }

// Subscribe returns a channel of messages and a function to unsubscribe.
func (h *Hub) Subscribe() (<-chan Message, func()) {
	ch := make(chan Message, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// Publish sends m to every subscriber.
func (h *Hub) Publish(m Message) {
	if m.At.IsZero() {
		m.At = time.Now()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- m:
		default:
		}
	}
}
