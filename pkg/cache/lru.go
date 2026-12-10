package cache

import (
	"container/list"
	"errors"
	"sync"
	"time"
)

type entry[K comparable, V any] struct {
	key       K
	value     V
	expiresAt time.Time
}

// LRU is a least-recently-used cache.
// It is safe for concurrent use.
// Expiration is lazy: Len and Keys may include expired entries.
type LRU[K comparable, V any] struct {
	mu       sync.Mutex
	capacity int
	items    map[K]*list.Element
	order    *list.List
	ttl      time.Duration
	now      func() time.Time
}

var ErrInvalidCapacity = errors.New("cache: capacity must be positive")

type options struct {
	ttl time.Duration
	now func() time.Time
}

type Option func(*options)

func WithTTL(ttl time.Duration) Option {
	return func(o *options) {
		if ttl > 0 {
			o.ttl = ttl
		}
	}
}

func WithClock(now func() time.Time) Option {
	return func(o *options) {
		if now != nil {
			o.now = now
		}
	}
}

func NewLRU[K comparable, V any](capacity int, opts ...Option) (*LRU[K, V], error) {
	if capacity <= 0 {
		return nil, ErrInvalidCapacity
	}

	cfg := options{
		now: time.Now,
	}

	for _, opt := range opts {
		opt(&cfg)
	}

	return &LRU[K, V]{
		capacity: capacity,
		items:    make(map[K]*list.Element),
		order:    list.New(),
		ttl:      cfg.ttl,
		now:      cfg.now,
	}, nil
}

func (c *LRU[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.items)
}

var _ Cache[string, int] = (*LRU[string, int])(nil)

func (c *LRU[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var zero V

	if elem, ok := c.items[key]; ok {
		item := elem.Value.(entry[K, V])

		if !item.expiresAt.IsZero() && !c.now().Before(item.expiresAt) {
			delete(c.items, key)
			c.order.Remove(elem)
			return zero, false
		}

		c.order.MoveToFront(elem)
		return item.value, true
	}

	return zero, false
}

func (c *LRU[K, V]) Put(key K, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()

	item := entry[K, V]{
		key:   key,
		value: value,
	}

	if c.ttl > 0 {
		item.expiresAt = c.now().Add(c.ttl)
	}

	if elem, ok := c.items[key]; ok {
		elem.Value = item
		c.order.MoveToFront(elem)
		return
	}

	if len(c.items) >= c.capacity {
		oldest := c.order.Back()
		oldEntry := oldest.Value.(entry[K, V])

		delete(c.items, oldEntry.key)
		c.order.Remove(oldest)
	}

	elem := c.order.PushFront(item)
	c.items[key] = elem
}

func (c *LRU[K, V]) Delete(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.items[key]; ok {
		delete(c.items, key)
		c.order.Remove(elem)
	}
}

func (c *LRU[K, V]) Keys() []K {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := make([]K, 0, len(c.items))

	for elem := c.order.Front(); elem != nil; elem = elem.Next() {
		item := elem.Value.(entry[K, V])
		keys = append(keys, item.key)
	}

	return keys
}
