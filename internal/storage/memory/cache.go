// Package memory implements the storage interfaces with plain Go maps.
//
// Cache is the edge's L1: the fastest place to find a response, but it
// lives inside one process, so every edge has its own copy and loses it
// on restart. RouteRepository exists so tests can run without Postgres.
package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"golang-proxy/internal/storage"
)

// Cache is an in-process storage.Cache. The zero value is not usable;
// call NewCache.
type Cache struct {
	// MaxEntries caps how many entries the cache holds; 0 means no cap.
	//
	// TODO(ex-6): it is not enforced yet, so a client that requests
	// /?a=1, /?a=2, ... grows this map until the process runs out of
	// memory. Evict the least recently used entry when Set goes over the cap.
	MaxEntries int

	mu    sync.Mutex
	items map[string]storage.Entry
	now   func() time.Time // replaced in tests to move time forward
}

// NewCache returns an empty cache.
func NewCache() *Cache {
	return &Cache{items: make(map[string]storage.Entry), now: time.Now}
}

// Get implements storage.Cache.
func (c *Cache) Get(_ context.Context, key string) (storage.Entry, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.items[key]
	if !ok {
		return storage.Entry{}, false, nil
	}
	if !c.now().Before(e.Expires) {
		delete(c.items, key) // expired: drop it on the way out
		return storage.Entry{}, false, nil
	}
	return e, true, nil
}

// Set implements storage.Cache.
func (c *Cache) Set(_ context.Context, key string, e storage.Entry) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.items[key] = e
	return nil
}

// Purge implements storage.Cache.
func (c *Cache) Purge(_ context.Context, prefix string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	n := 0
	for key := range c.items {
		if storage.KeyUnder(key, prefix) {
			delete(c.items, key)
			n++
		}
	}
	return n, nil
}

// List implements storage.Cache.
func (c *Cache) List(_ context.Context) ([]storage.Item, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	items := make([]storage.Item, 0, len(c.items))
	for key, e := range c.items {
		if !now.Before(e.Expires) {
			continue
		}
		items = append(items, storage.Item{
			Key:     key,
			Status:  e.Status,
			Bytes:   len(e.Body),
			TTLLeft: int(e.Expires.Sub(now).Seconds()),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	return items, nil
}

// Len returns how many entries are stored, expired ones included.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}
