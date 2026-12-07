// Package storage holds the data types the proxy works with and the
// interfaces that hide where that data lives.
//
// The rest of the code only talks to these interfaces:
//
//   - RouteRepository is the control plane's source of truth (Postgres).
//   - Cache stores responses. The edge has two of them: a small local
//     one in its own memory (L1) and a shared one in Redis (L2).
//
// Swapping Postgres for another database, or Redis for Memcached, means
// writing a new implementation here; edge and admin do not change.
package storage

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ErrNotFound is returned when the thing asked for does not exist.
var ErrNotFound = errors.New("not found")

// Route tells the edge where to send requests whose path starts with Prefix.
type Route struct {
	Prefix   string `json:"prefix"`    // "/api", or "/" for everything
	Upstream string `json:"upstream"`  // "http://localhost:9000"
	CacheTTL int    `json:"cache_ttl"` // seconds; 0 means never cache
}

// Edge is what an edge says about itself in its heartbeat. The admin
// only shows it; nothing routes by it.
type Edge struct {
	URL      string    `json:"url"`      // where clients reach this edge: "http://localhost:8080"
	Prefixes []string  `json:"prefixes"` // routes it has loaded right now
	SeenAt   time.Time `json:"seen_at"`  // time of the last heartbeat
}

// Matches reports whether path belongs to this route.
func (r Route) Matches(path string) bool {
	return PathUnder(path, r.Prefix)
}

// PathUnder reports whether path is prefix itself or below it, comparing
// whole segments: "/api" covers "/api" and "/api/users", not "/apiary".
func PathUnder(path, prefix string) bool {
	if prefix == "/" {
		return true
	}
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := path[len(prefix):]
	return rest == "" || rest[0] == '/'
}

// RouteRepository stores routes. Prefix is the primary key.
type RouteRepository interface {
	List(ctx context.Context) ([]Route, error)
	// Save inserts the route, or replaces the one with the same prefix.
	Save(ctx context.Context, r Route) error
	// Delete removes a route. It returns ErrNotFound if there is none.
	Delete(ctx context.Context, prefix string) error
}

// Entry is one stored response.
type Entry struct {
	Status  int         `json:"status"`
	Header  http.Header `json:"header"`
	Body    []byte      `json:"body"`
	Expires time.Time   `json:"expires"`
}

// Item describes a cached entry without its body, for the admin UI.
type Item struct {
	Key     string `json:"key"`
	Status  int    `json:"status"`
	Bytes   int    `json:"bytes"`
	TTLLeft int    `json:"ttl_left"` // seconds
}

// Cache stores responses by key until they expire.
type Cache interface {
	// Get returns the entry and true, or false if it is missing or expired.
	Get(ctx context.Context, key string) (Entry, bool, error)
	// Set stores the entry until e.Expires.
	Set(ctx context.Context, key string, e Entry) error
	// Purge removes every key whose path is under prefix and returns how
	// many were removed. Purge("/") empties the cache.
	Purge(ctx context.Context, prefix string) (int, error)
	// List describes every live entry.
	List(ctx context.Context) ([]Item, error)
}

// KeyUnder reports whether a cache key (a request URI such as
// "/img/a.png?w=100") belongs under prefix. The query is ignored.
func KeyUnder(key, prefix string) bool {
	path, _, _ := strings.Cut(key, "?")
	return PathUnder(path, prefix)
}
