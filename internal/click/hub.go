package click

import (
	"context"
	"sync"
)

const subscriberBuffer = 64

type Hub struct {
	mu     sync.Mutex
	subs   map[string]map[chan Click]struct{}
	closed bool
}

var _ Publisher = (*Hub)(nil)

func NewHub() *Hub {
	return &Hub{
		subs: make(map[string]map[chan Click]struct{}),
	}
}

func (h *Hub) Publish(c Click) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for ch := range h.subs[c.OwnerID] {
		select {
		case ch <- c:
		default:
			// A slow subscriber misses the event.
		}
	}
}

func (h *Hub) Subscribe(ctx context.Context, ownerID string) (<-chan Click, func()) {
	ch := make(chan Click, subscriberBuffer)

	h.mu.Lock()

	if h.closed || ownerID == "" || ctx.Err() != nil {
		close(ch)
		h.mu.Unlock()
		return ch, func() {}
	}

	if h.subs[ownerID] == nil {
		h.subs[ownerID] = make(map[chan Click]struct{})
	}

	h.subs[ownerID][ch] = struct{}{}
	h.mu.Unlock()

	remove := func() {
		h.mu.Lock()
		defer h.mu.Unlock()

		group := h.subs[ownerID]
		if _, ok := group[ch]; ok {
			delete(group, ch)
			close(ch)

			if len(group) == 0 {
				delete(h.subs, ownerID)
			}
		}
	}

	stop := context.AfterFunc(ctx, remove)

	return ch, func() {
		stop()
		remove()
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return
	}

	h.closed = true

	for _, group := range h.subs {
		for ch := range group {
			close(ch)
		}
	}

	clear(h.subs)
}
