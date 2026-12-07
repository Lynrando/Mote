package events

import (
	"sync"
	"sync/atomic"

	"github.com/Lynrando/Mote/internal/model"
)

// Broker broadcasts local write mutation events to connected SSE clients (/api/v1/events).
type Broker struct {
	mu   sync.RWMutex
	subs map[chan model.ChangeEvent]struct{}
	seq  atomic.Uint64
}

// Seq returns the monotonic count of events published through this broker.
func (b *Broker) Seq() uint64 {
	if b == nil {
		return 0
	}
	return b.seq.Load()
}

// NewBroker constructs an in-memory SSE event broker.
func NewBroker() *Broker {
	return &Broker{
		subs: make(map[chan model.ChangeEvent]struct{}),
	}
}

// Subscribe registers a buffered event channel and returns an unsubscribe cleanup function.
func (b *Broker) Subscribe() (<-chan model.ChangeEvent, func()) {
	ch := make(chan model.ChangeEvent, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			close(ch)
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish non-blockingly delivers ev to all active subscribers.
func (b *Broker) Publish(ev model.ChangeEvent) {
	if b == nil {
		return
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	b.seq.Add(1)
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Slow consumer: drop oldest / skip to avoid blocking writers.
		}
	}
}
