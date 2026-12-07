package edge

import (
	"context"
	"time"

	"golang-proxy/internal/bus"
	"golang-proxy/internal/storage"
)

// Source is where the edge gets its configuration. *bus.Bus is one.
// It is an interface so tests can drive the edge without Redis.
type Source interface {
	Routes(ctx context.Context) ([]storage.Route, error)
	Listen(ctx context.Context, handle func(bus.Event)) error
}

// Sync keeps the edge in step with the control plane until ctx is done.
//
// It loads the snapshot once, then reacts to pub/sub events. Because
// pub/sub drops messages sent while we are disconnected, it also reloads
// the snapshot every `every` and after each reconnect.
func (e *Edge) Sync(ctx context.Context, src Source, every time.Duration) {
	e.reload(ctx, src)

	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				e.reload(ctx, src)
			}
		}
	}()

	for ctx.Err() == nil {
		err := src.Listen(ctx, func(ev bus.Event) { e.apply(ctx, src, ev) })
		if err != nil {
			e.log.Warn("lost the event stream, retrying", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			e.reload(ctx, src) // catch up on whatever we missed
		}
	}
}

// Announcer lets the control plane see this edge. *bus.Bus is one.
type Announcer interface {
	Announce(ctx context.Context, e storage.Edge) error
}

// Heartbeat tells the control plane every `every` that this edge is
// alive at url and which routes it has loaded, until ctx is done.
// It is for display only: routing works the same without it.
func (e *Edge) Heartbeat(ctx context.Context, to Announcer, url string, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		info := storage.Edge{URL: url, Prefixes: []string{}}
		for _, rt := range e.Routes() {
			info.Prefixes = append(info.Prefixes, rt.Prefix)
		}
		if err := to.Announce(ctx, info); err != nil {
			e.log.Warn("heartbeat failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// apply handles one event from the control plane.
func (e *Edge) apply(ctx context.Context, src Source, ev bus.Event) {
	switch ev.Kind {
	case bus.KindRoutes:
		e.reload(ctx, src)
	case bus.KindPurge:
		// L2 was already purged by admin; only our own L1 is left.
		n, _ := e.local.Purge(ctx, ev.Prefix)
		e.log.Info("purged local cache", "prefix", ev.Prefix, "entries", n)
	}
}

// reload replaces the route table with the snapshot. On error the old
// table stays: serving yesterday's routes beats serving none.
func (e *Edge) reload(ctx context.Context, src Source) {
	routes, err := src.Routes(ctx)
	if err != nil {
		e.log.Warn("cannot load routes, keeping the old ones", "err", err)
		return
	}
	e.SetRoutes(routes)
}
