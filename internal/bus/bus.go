// Package bus carries changes from the control plane to every edge
// through Redis.
//
// Two Redis features are used together:
//
//   - A snapshot key holds the full route list as JSON. An edge reads it
//     at start-up and on a timer, so it can always rebuild its state.
//   - A pub/sub channel says "something changed" right away. Pub/sub is
//     fire-and-forget: an edge that is disconnected at that moment never
//     sees the message. That is why the snapshot and the timer exist.
//
// The other direction is only for display: each edge writes a heartbeat
// into a hash (Announce), so the admin can list the live edges (Edges)
// without ever calling one.
package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/storage"
)

const (
	channel     = "proxy:events"
	snapshotKey = "proxy:routes"
	edgesKey    = "proxy:edges" // hash: edge URL → its last heartbeat as JSON
)

// EdgeTimeout is how long an edge may stay silent before Edges drops it.
// Edges send a heartbeat a few times within it.
const EdgeTimeout = 10 * time.Second

// Kinds of Event.
const (
	KindRoutes = "routes" // the route list changed: reload the snapshot
	KindPurge  = "purge"  // drop cached entries under Prefix
)

// Event is one message on the channel.
type Event struct {
	Kind   string `json:"kind"`
	Prefix string `json:"prefix,omitempty"`
}

// Bus publishes and receives events over Redis.
type Bus struct {
	rdb *redis.Client
}

// New returns a bus that uses rdb.
func New(rdb *redis.Client) *Bus {
	return &Bus{rdb: rdb}
}

// PublishRoutes stores the full route list as the snapshot, then tells
// every edge to reload it.
func (b *Bus) PublishRoutes(ctx context.Context, routes []storage.Route) error {
	raw, err := json.Marshal(routes)
	if err != nil {
		return fmt.Errorf("encode routes: %w", err)
	}
	if err := b.rdb.Set(ctx, snapshotKey, raw, 0).Err(); err != nil {
		return fmt.Errorf("save snapshot: %w", err)
	}
	return b.publish(ctx, Event{Kind: KindRoutes})
}

// PublishPurge tells every edge to drop its local entries under prefix.
func (b *Bus) PublishPurge(ctx context.Context, prefix string) error {
	return b.publish(ctx, Event{Kind: KindPurge, Prefix: prefix})
}

// Routes reads the snapshot. It returns an empty list if none exists yet.
func (b *Bus) Routes(ctx context.Context) ([]storage.Route, error) {
	raw, err := b.rdb.Get(ctx, snapshotKey).Bytes()
	if err == redis.Nil {
		return []storage.Route{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read snapshot: %w", err)
	}
	var routes []storage.Route
	if err := json.Unmarshal(raw, &routes); err != nil {
		return nil, fmt.Errorf("decode snapshot: %w", err)
	}
	return routes, nil
}

// Listen calls handle for every event until ctx is cancelled or the
// connection breaks. It returns only after the subscription is active,
// or with the error that prevented it.
func (b *Bus) Listen(ctx context.Context, handle func(Event)) error {
	sub := b.rdb.Subscribe(ctx, channel)
	defer sub.Close()

	if _, err := sub.Receive(ctx); err != nil { // wait for "subscribed"
		return fmt.Errorf("subscribe: %w", err)
	}

	msgs := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgs:
			if !ok {
				return fmt.Errorf("subscription closed")
			}
			var ev Event
			if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
				continue // not ours; ignore
			}
			handle(ev)
		}
	}
}

// Announce records a heartbeat from an edge: it is alive, reachable at
// e.URL, and has e.Prefixes loaded.
func (b *Bus) Announce(ctx context.Context, e storage.Edge) error {
	e.SeenAt = time.Now()
	raw, _ := json.Marshal(e) // Edge always encodes
	if err := b.rdb.HSet(ctx, edgesKey, e.URL, raw).Err(); err != nil {
		return fmt.Errorf("announce: %w", err)
	}
	return nil
}

// Edges returns the edges heard from within EdgeTimeout, sorted by URL.
// Older entries belong to edges that stopped or crashed, so they are
// deleted here.
func (b *Bus) Edges(ctx context.Context) ([]storage.Edge, error) {
	all, err := b.rdb.HGetAll(ctx, edgesKey).Result()
	if err != nil {
		return nil, fmt.Errorf("read edges: %w", err)
	}
	edges := []storage.Edge{}
	for url, raw := range all {
		var e storage.Edge
		if json.Unmarshal([]byte(raw), &e) != nil || time.Since(e.SeenAt) > EdgeTimeout {
			b.rdb.HDel(ctx, edgesKey, url) // gone; best effort
			continue
		}
		edges = append(edges, e)
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].URL < edges[j].URL })
	return edges, nil
}

func (b *Bus) publish(ctx context.Context, ev Event) error {
	raw, _ := json.Marshal(ev) // Event always encodes
	if err := b.rdb.Publish(ctx, channel, raw).Err(); err != nil {
		return fmt.Errorf("publish %s: %w", ev.Kind, err)
	}
	return nil
}
