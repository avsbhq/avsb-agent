// Package notifications fans out datafile-update events to SSE
// subscribers. Lives in-process; subscribers are gone when the process
// dies (intentional — the gateway is a stateless sidecar).
package notifications

import "sync"

// Event is a single fan-out payload pushed to subscribers.
type Event struct {
	Type        string `json:"type"`
	PublishedAt string `json:"publishedAt,omitempty"`
}

// Hub is a goroutine-safe fan-out registry.
type Hub struct {
	mu          sync.RWMutex
	subscribers map[chan Event]struct{}
}

// NewHub returns an empty Hub.
func NewHub() *Hub {
	return &Hub{subscribers: map[chan Event]struct{}{}}
}

// Subscribe registers a new buffered channel and returns it along with
// an unsubscribe func. The buffer is 8 so a slow subscriber does not
// stall the publisher; overflow events are dropped silently.
func (h *Hub) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 8)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subscribers[ch]; ok {
			delete(h.subscribers, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// Publish fans an event to every subscriber. Non-blocking — a full
// channel drops the event for that subscriber.
func (h *Hub) Publish(e Event) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subscribers {
		select {
		case ch <- e:
		default:
			// Drop on overflow — SSE is best-effort.
		}
	}
}

// SubscriberCount returns the current number of registered subscribers.
func (h *Hub) SubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subscribers)
}
