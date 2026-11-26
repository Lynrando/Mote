package hub

import (
	"sync"

	"github.com/Lynrando/Mote/internal/model"
)

const defaultSubscriberBuf = 64

// Hub is a lightweight in-memory SSE broadcaster.
// It only fans out tiny wake frames so clients trigger /sync/pull.
type Hub struct {
	mu   sync.RWMutex
	subs map[chan model.SSEEvent]struct{}
}

// New creates a new Hub.
func New() *Hub {
	return &Hub{
		subs: make(map[chan model.SSEEvent]struct{}),
	}
}

// Subscribe registers a new SSE listener and returns its event channel and an unsubscribe callback.
func (h *Hub) Subscribe() (<-chan model.SSEEvent, func()) {
	ch := make(chan model.SSEEvent, defaultSubscriberBuf)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.subs[ch]; ok {
				delete(h.subs, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish sends one event to all active subscribers without blocking slow consumers.
func (h *Hub) Publish(ev model.SSEEvent) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
			// Slow consumer: drop frame safely; client catches up via /sync/pull.
		}
	}
}

// PublishBatch publishes multiple events in sequence.
func (h *Hub) PublishBatch(events []model.SSEEvent) {
	if len(events) == 0 {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, ev := range events {
		for ch := range h.subs {
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// SubscriberCount returns the number of currently connected SSE listeners.
func (h *Hub) SubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}
