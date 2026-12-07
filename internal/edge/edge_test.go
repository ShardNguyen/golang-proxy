package edge

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/bus"
	"golang-proxy/internal/storage"
	"golang-proxy/internal/storage/memory"
)

func TestMissThenHitLocal(t *testing.T) {
	o := newOrigin(t, hello)
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: o.URL, CacheTTL: 60})

	first := get(t, e.URL+"/a")
	second := get(t, e.URL+"/a")

	if first.cache() != miss || second.cache() != hitLocal {
		t.Fatalf("X-Cache = %s then %s, want MISS then HIT-LOCAL", first.cache(), second.cache())
	}
	if second.body != "hello /a" {
		t.Fatalf("cached body = %q", second.body)
	}
	if o.hits.Load() != 1 {
		t.Fatalf("origin hit %d times, want 1", o.hits.Load())
	}
}

func TestHitSharedRefillsLocal(t *testing.T) {
	o := newOrigin(t, hello)
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: o.URL, CacheTTL: 60})

	get(t, e.URL+"/a")
	// Pretend this is another edge: L1 is empty, L2 (Redis) is shared.
	_, _ = e.local.Purge(context.Background(), "/")

	if r := get(t, e.URL+"/a"); r.cache() != hitShared {
		t.Fatalf("X-Cache = %s, want HIT-SHARED", r.cache())
	}
	if r := get(t, e.URL+"/a"); r.cache() != hitLocal {
		t.Fatalf("X-Cache = %s, want HIT-LOCAL after the L2 hit", r.cache())
	}
	if o.hits.Load() != 1 {
		t.Fatalf("origin hit %d times, want 1", o.hits.Load())
	}
}

func TestLocalTTLIsCapped(t *testing.T) {
	o := newOrigin(t, hello)
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: o.URL, CacheTTL: 3600})
	get(t, e.URL+"/a")

	items, _ := e.local.List(context.Background())
	if len(items) != 1 || items[0].TTLLeft > int(localMaxTTL.Seconds()) {
		t.Fatalf("L1 items = %+v, want one with TTL <= %s", items, localMaxTTL)
	}
	items, _ = e.shared.List(context.Background())
	if len(items) != 1 || items[0].TTLLeft < 3000 {
		t.Fatalf("L2 items = %+v, want the route's full TTL", items)
	}
}

func TestQueryIsPartOfKey(t *testing.T) {
	o := newOrigin(t, hello)
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: o.URL, CacheTTL: 60})

	get(t, e.URL+"/a?v=1")
	if r := get(t, e.URL+"/a?v=2"); r.cache() != miss || r.body != "hello /a?v=2" {
		t.Fatalf("got %s %q, want a MISS with its own body", r.cache(), r.body)
	}
}

func TestBypass(t *testing.T) {
	o := newOrigin(t, hello)
	e := newEdge(t,
		storage.Route{Prefix: "/", Upstream: o.URL, CacheTTL: 60},
		storage.Route{Prefix: "/live", Upstream: o.URL, CacheTTL: 0},
	)
	tests := []struct {
		name   string
		path   string
		header []string
	}{
		{"route with TTL 0", "/live/score", nil},
		{"Authorization header", "/me", []string{"Authorization", "Bearer x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 2 {
				if r := get(t, e.URL+tt.path, tt.header...); r.cache() != bypass {
					t.Fatalf("X-Cache = %s, want BYPASS", r.cache())
				}
			}
		})
	}
}

func TestNotStored(t *testing.T) {
	o := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/private":
			w.Header().Set("Cache-Control", "private")
		case "/no-store":
			w.Header().Set("Cache-Control", "no-store")
		case "/login":
			w.Header().Set("Set-Cookie", "session=secret")
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		}
	})
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: o.URL, CacheTTL: 60})

	for _, path := range []string{"/private", "/no-store", "/login", "/missing"} {
		get(t, e.URL+path)
		if r := get(t, e.URL+path); r.cache() != miss {
			t.Errorf("%s: second X-Cache = %s, want MISS (must not be stored)", path, r.cache())
		}
	}
}

func TestLongestPrefixWins(t *testing.T) {
	a := newOrigin(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("A")) })
	b := newOrigin(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("B")) })
	e := newEdge(t,
		storage.Route{Prefix: "/", Upstream: a.URL},
		storage.Route{Prefix: "/api", Upstream: b.URL},
	)
	for path, want := range map[string]string{"/api/users": "B", "/api": "B", "/apiary": "A", "/": "A"} {
		if r := get(t, e.URL+path); r.body != want {
			t.Errorf("%s went to %s, want %s", path, r.body, want)
		}
	}
}

func TestNoRoute(t *testing.T) {
	e := newEdge(t)
	if r := get(t, e.URL+"/a"); r.status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", r.status)
	}
}

func TestOriginDown(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close() // nothing listens on this address any more
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: dead.URL, CacheTTL: 60})

	if r := get(t, e.URL+"/a"); r.status != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", r.status)
	}
}

func TestSharedCacheDownStillServes(t *testing.T) {
	o := newOrigin(t, hello)
	local := memory.NewCache()
	e := New(local, brokenCache{})
	e.log = slog.New(slog.DiscardHandler)
	e.SetRoutes([]storage.Route{{Prefix: "/", Upstream: o.URL, CacheTTL: 60}})
	srv := httptest.NewServer(e.Handler())
	defer srv.Close()

	first := get(t, srv.URL+"/a")
	second := get(t, srv.URL+"/a")
	if first.status != http.StatusOK || first.cache() != miss {
		t.Fatalf("first = %d %s, want 200 MISS", first.status, first.cache())
	}
	if second.cache() != hitLocal {
		t.Fatalf("second X-Cache = %s, want HIT-LOCAL (L1 still works)", second.cache())
	}
}

func TestOriginSeesClientIP(t *testing.T) {
	seen := make(chan string, 1)
	o := newOrigin(t, func(_ http.ResponseWriter, r *http.Request) { seen <- r.Header.Get("X-Forwarded-For") })
	e := newEdge(t, storage.Route{Prefix: "/", Upstream: o.URL})

	get(t, e.URL+"/a")
	if xff := <-seen; !strings.HasPrefix(xff, "127.0.0.1") {
		t.Fatalf("X-Forwarded-For = %q, want the client IP", xff)
	}
}

func TestSyncFollowsControlPlane(t *testing.T) {
	mr := miniredis.RunT(t)
	b := bus.New(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	e := newEdge(t)
	_ = e.local.Set(ctx, "/img/a.png", storage.Entry{Expires: time.Now().Add(time.Minute)})
	go e.Sync(ctx, b, time.Hour)

	waitFor(t, func() bool { return mr.PubSubNumSub("proxy:events")["proxy:events"] > 0 })
	_ = b.PublishRoutes(ctx, []storage.Route{{Prefix: "/", Upstream: "http://o"}})
	waitFor(t, func() bool { return len(e.Routes()) == 1 })

	_ = b.PublishPurge(ctx, "/img")
	waitFor(t, func() bool { return e.local.Len() == 0 })
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met within 2s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// announcer records heartbeats.
type announcer chan storage.Edge

func (a announcer) Announce(_ context.Context, e storage.Edge) error {
	a <- e
	return nil
}

func TestHeartbeatReportsRoutes(t *testing.T) {
	e := New(memory.NewCache(), memory.NewCache())
	e.SetRoutes([]storage.Route{{Prefix: "/"}, {Prefix: "/api"}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	beats := make(announcer, 1)
	go e.Heartbeat(ctx, beats, "http://localhost:8080", time.Hour)

	select {
	case got := <-beats: // the first one is sent right away
		if got.URL != "http://localhost:8080" || len(got.Prefixes) != 2 || got.Prefixes[0] != "/api" {
			t.Fatalf("heartbeat = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no heartbeat at start-up")
	}
}
