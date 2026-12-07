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
package bus

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/storage"
)

const (
	channel     = "proxy:events"
	snapshotKey = "proxy:routes"
)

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

func (b *Bus) publish(ctx context.Context, ev Event) error {
	raw, _ := json.Marshal(ev) // Event always encodes
	if err := b.rdb.Publish(ctx, channel, raw).Err(); err != nil {
		return fmt.Errorf("publish %s: %w", ev.Kind, err)
	}
	return nil
}
