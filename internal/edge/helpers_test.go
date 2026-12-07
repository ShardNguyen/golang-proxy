package edge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"golang-proxy/internal/storage"
	"golang-proxy/internal/storage/memory"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	gin.DefaultWriter = io.Discard // no access log in test output
	os.Exit(m.Run())
}

// origin is a fake backend that counts the requests it gets.
type origin struct {
	*httptest.Server
	hits atomic.Int32
}

func newOrigin(t *testing.T, h http.HandlerFunc) *origin {
	t.Helper()
	o := &origin{}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(o.Close)
	return o
}

// hello answers 200 with the request URI.
func hello(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, "hello "+r.URL.RequestURI())
}

// testEdge is an Edge plus the URL it listens on. Both cache levels are
// memory.Cache so the test can look inside them.
type testEdge struct {
	*Edge
	URL           string
	local, shared *memory.Cache
}

func newEdge(t *testing.T, routes ...storage.Route) *testEdge {
	t.Helper()
	local, shared := memory.NewCache(), memory.NewCache()
	e := New(local, shared)
	e.log = slog.New(slog.DiscardHandler)
	e.SetRoutes(routes)

	// A real server, not httptest.NewRecorder: ReverseProxy needs a
	// ResponseWriter that supports everything a real connection does.
	srv := httptest.NewServer(e.Handler())
	t.Cleanup(srv.Close)
	return &testEdge{Edge: e, URL: srv.URL, local: local, shared: shared}
}

type reply struct {
	status int
	body   string
	header http.Header
}

func (r reply) cache() string { return r.header.Get("X-Cache") }

// get sends GET url with optional header pairs: get(t, u, "Authorization", "x").
func get(t *testing.T, url string, header ...string) reply {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return reply{status: resp.StatusCode, body: string(body), header: resp.Header}
}

// brokenCache fails every call, like a Redis that is down.
type brokenCache struct{}

var errDown = errors.New("redis: connection refused")

func (brokenCache) Get(context.Context, string) (storage.Entry, bool, error) {
	return storage.Entry{}, false, errDown
}
func (brokenCache) Set(context.Context, string, storage.Entry) error { return errDown }
func (brokenCache) Purge(context.Context, string) (int, error)       { return 0, errDown }
func (brokenCache) List(context.Context) ([]storage.Item, error)     { return nil, errDown }
