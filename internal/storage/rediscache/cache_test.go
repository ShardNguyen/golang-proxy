package rediscache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/storage"
)

// newCache returns a Cache on miniredis, an in-memory Redis for tests.
func newCache(t *testing.T) (*Cache, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return New(redis.NewClient(&redis.Options{Addr: mr.Addr()})), mr
}

func TestCacheRoundTrip(t *testing.T) {
	ctx := context.Background()
	c, mr := newCache(t)

	in := storage.Entry{Status: 200, Body: []byte("hi"), Expires: time.Now().Add(time.Minute)}
	in.Header = map[string][]string{"Content-Type": {"text/plain"}}
	if err := c.Set(ctx, "/a?x=1", in); err != nil {
		t.Fatal(err)
	}

	out, ok, err := c.Get(ctx, "/a?x=1")
	if err != nil || !ok {
		t.Fatalf("Get = %v, %v", ok, err)
	}
	if string(out.Body) != "hi" || out.Header.Get("Content-Type") != "text/plain" {
		t.Fatalf("got %+v", out)
	}

	mr.FastForward(time.Minute) // Redis drops the key at its TTL
	if _, ok, _ := c.Get(ctx, "/a?x=1"); ok {
		t.Fatal("entry must expire")
	}
}

func TestCachePurgeAndList(t *testing.T) {
	ctx := context.Background()
	c, mr := newCache(t)
	later := time.Now().Add(time.Minute)
	for _, key := range []string{"/img/a.png", "/img/b.png?w=1", "/imgs/c.png"} {
		_ = c.Set(ctx, key, storage.Entry{Status: 200, Expires: later})
	}
	mr.Set("other", "not ours") // purge must leave other data alone

	n, err := c.Purge(ctx, "/img")
	if err != nil || n != 2 {
		t.Fatalf("Purge = %d, %v; want 2", n, err)
	}
	items, _ := c.List(ctx)
	if len(items) != 1 || items[0].Key != "/imgs/c.png" {
		t.Fatalf("left %+v", items)
	}
	if !mr.Exists("other") {
		t.Fatal("purge deleted a key it does not own")
	}
}

func TestCacheReportsRedisDown(t *testing.T) {
	c, mr := newCache(t)
	mr.Close()
	if _, _, err := c.Get(context.Background(), "/a"); err == nil {
		t.Fatal("want an error when Redis is down, so the edge can log it")
	}
}
