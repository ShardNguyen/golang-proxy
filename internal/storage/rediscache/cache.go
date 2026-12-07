// Package rediscache implements storage.Cache on Redis.
//
// This is the edge's L2: every edge process reads and writes the same
// Redis, so a response fetched by one edge is a hit for all the others,
// and it survives an edge restart. It is slower than L1 (a network round
// trip) but much faster than the origin.
package rediscache

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/storage"
)

// keyPrefix keeps cache keys apart from other data in the same Redis.
const keyPrefix = "cache:"

// Cache is a storage.Cache backed by Redis.
type Cache struct {
	rdb *redis.Client
}

// New returns a cache that uses rdb.
func New(rdb *redis.Client) *Cache {
	return &Cache{rdb: rdb}
}

// Get implements storage.Cache.
func (c *Cache) Get(ctx context.Context, key string) (storage.Entry, bool, error) {
	raw, err := c.rdb.Get(ctx, keyPrefix+key).Bytes()
	if err == redis.Nil {
		return storage.Entry{}, false, nil
	}
	if err != nil {
		return storage.Entry{}, false, fmt.Errorf("redis get %q: %w", key, err)
	}

	var e storage.Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return storage.Entry{}, false, fmt.Errorf("decode %q: %w", key, err)
	}
	return e, true, nil
}

// Set implements storage.Cache. Redis deletes the key by itself when the
// TTL runs out, so there is no cleanup code here.
func (c *Cache) Set(ctx context.Context, key string, e storage.Entry) error {
	ttl := time.Until(e.Expires)
	if ttl <= 0 {
		return nil
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode %q: %w", key, err)
	}
	if err := c.rdb.Set(ctx, keyPrefix+key, raw, ttl).Err(); err != nil {
		return fmt.Errorf("redis set %q: %w", key, err)
	}
	return nil
}

// Purge implements storage.Cache. It walks keys with SCAN rather than
// KEYS, because KEYS blocks Redis while it reads the whole keyspace.
func (c *Cache) Purge(ctx context.Context, prefix string) (int, error) {
	keys, err := c.keys(ctx)
	if err != nil {
		return 0, err
	}

	var doomed []string
	for _, k := range keys {
		if storage.KeyUnder(strings.TrimPrefix(k, keyPrefix), prefix) {
			doomed = append(doomed, k)
		}
	}
	if len(doomed) == 0 {
		return 0, nil
	}
	n, err := c.rdb.Del(ctx, doomed...).Result()
	if err != nil {
		return 0, fmt.Errorf("redis del: %w", err)
	}
	return int(n), nil
}

// List implements storage.Cache.
func (c *Cache) List(ctx context.Context) ([]storage.Item, error) {
	keys, err := c.keys(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]storage.Item, 0, len(keys))
	for _, k := range keys {
		key := strings.TrimPrefix(k, keyPrefix)
		e, ok, err := c.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue // expired between SCAN and GET
		}
		items = append(items, storage.Item{
			Key:     key,
			Status:  e.Status,
			Bytes:   len(e.Body),
			TTLLeft: int(time.Until(e.Expires).Seconds()),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	return items, nil
}

// keys returns every cache key, prefix included.
func (c *Cache) keys(ctx context.Context) ([]string, error) {
	var keys []string
	iter := c.rdb.Scan(ctx, 0, keyPrefix+"*", 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("redis scan: %w", err)
	}
	return keys, nil
}
