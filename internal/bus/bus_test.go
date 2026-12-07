package bus

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/storage"
)

func TestRoutesSnapshot(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	b := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}))

	routes, err := b.Routes(ctx)
	if err != nil || len(routes) != 0 {
		t.Fatalf("empty Redis: Routes = %v, %v", routes, err)
	}

	want := []storage.Route{{Prefix: "/", Upstream: "http://o", CacheTTL: 30}}
	if err := b.PublishRoutes(ctx, want); err != nil {
		t.Fatal(err)
	}
	routes, _ = b.Routes(ctx)
	if len(routes) != 1 || routes[0] != want[0] {
		t.Fatalf("Routes = %+v", routes)
	}
}

func TestListenReceivesEvents(t *testing.T) {
	mr := miniredis.RunT(t)
	b := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan Event, 2)
	ready := make(chan struct{})
	go func() {
		// Listen blocks; wait until miniredis sees the subscriber.
		for mr.PubSubNumSub(channel)[channel] == 0 {
			time.Sleep(time.Millisecond)
		}
		close(ready)
	}()
	go func() { _ = b.Listen(ctx, func(ev Event) { got <- ev }) }()
	<-ready

	_ = b.PublishRoutes(ctx, nil)
	_ = b.PublishPurge(ctx, "/img")

	for _, want := range []Event{{Kind: KindRoutes}, {Kind: KindPurge, Prefix: "/img"}} {
		select {
		case ev := <-got:
			if ev != want {
				t.Fatalf("got %+v, want %+v", ev, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("no event, want %+v", want)
		}
	}
}

func TestEdgesShowsLiveEdgesOnly(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	b := New(rdb)

	if err := b.Announce(ctx, storage.Edge{URL: "http://localhost:8081", Prefixes: []string{"/"}}); err != nil {
		t.Fatal(err)
	}
	_ = b.Announce(ctx, storage.Edge{URL: "http://localhost:8080"})

	// An edge that crashed a minute ago: its last heartbeat is still there.
	old, _ := json.Marshal(storage.Edge{URL: "http://dead:8080", SeenAt: time.Now().Add(-time.Minute)})
	rdb.HSet(ctx, edgesKey, "http://dead:8080", old)

	edges, err := b.Edges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(edges) != 2 || edges[0].URL != "http://localhost:8080" || edges[1].Prefixes[0] != "/" {
		t.Fatalf("Edges = %+v, want the two live ones sorted by URL", edges)
	}
	if mr.HGet(edgesKey, "http://dead:8080") != "" {
		t.Error("the dead edge should have been deleted")
	}
}
