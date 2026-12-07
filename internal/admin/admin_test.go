package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"golang-proxy/internal/storage"
	"golang-proxy/internal/storage/memory"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	gin.DefaultWriter = io.Discard
	m.Run()
}

// fakePub records what the admin would have told the edges, and plays
// back a fixed list of edges.
type fakePub struct {
	mu     sync.Mutex
	routes [][]storage.Route
	purges []string
	edges  []storage.Edge
}

func (p *fakePub) Edges(context.Context) ([]storage.Edge, error) {
	return p.edges, nil
}

func (p *fakePub) PublishRoutes(_ context.Context, routes []storage.Route) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.routes = append(p.routes, routes)
	return nil
}

func (p *fakePub) PublishPurge(_ context.Context, prefix string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.purges = append(p.purges, prefix)
	return nil
}

type testAdmin struct {
	*Admin
	repo  *memory.RouteRepository
	cache *memory.Cache
	pub   *fakePub
}

func newAdmin() testAdmin {
	ta := testAdmin{repo: memory.NewRouteRepository(), cache: memory.NewCache(), pub: &fakePub{}}
	ta.Admin = New(ta.repo, ta.cache, ta.pub)
	return ta
}

// call sends one request to the admin and returns the recorder.
func (ta testAdmin) call(method, target, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	ta.Handler().ServeHTTP(w, req)
	return w
}

func TestSaveRoutePublishes(t *testing.T) {
	ta := newAdmin()

	w := ta.call(http.MethodPost, "/api/routes", `{"prefix":"/api/","upstream":"http://a:9000/","cache_ttl":30}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}

	want := storage.Route{Prefix: "/api", Upstream: "http://a:9000", CacheTTL: 30}
	saved, _ := ta.repo.List(context.Background())
	if len(saved) != 1 || saved[0] != want {
		t.Fatalf("stored %+v, want the cleaned route %+v", saved, want)
	}
	if len(ta.pub.routes) != 1 || len(ta.pub.routes[0]) != 1 {
		t.Fatalf("published %v, want one snapshot with one route", ta.pub.routes)
	}
}

func TestSaveRouteRejectsBadInput(t *testing.T) {
	tests := map[string]string{
		"not JSON":        `prefix=/`,
		"no slash":        `{"prefix":"api","upstream":"http://a:9000"}`,
		"no scheme":       `{"prefix":"/","upstream":"a:9000"}`,
		"ftp upstream":    `{"prefix":"/","upstream":"ftp://a"}`,
		"no host":         `{"prefix":"/","upstream":"http://"}`,
		"negative ttl":    `{"prefix":"/","upstream":"http://a","cache_ttl":-1}`,
		"ttl is a string": `{"prefix":"/","upstream":"http://a","cache_ttl":"30"}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			ta := newAdmin()
			if w := ta.call(http.MethodPost, "/api/routes", body); w.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400", w.Code)
			}
			if len(ta.pub.routes) != 0 {
				t.Fatal("bad input must not reach the edges")
			}
		})
	}
}

func TestDeleteRoute(t *testing.T) {
	ta := newAdmin()
	_ = ta.repo.Save(context.Background(), storage.Route{Prefix: "/a", Upstream: "http://a"})

	if w := ta.call(http.MethodDelete, "/api/routes?prefix=/nope", ""); w.Code != http.StatusNotFound {
		t.Fatalf("missing route: status %d, want 404", w.Code)
	}
	if w := ta.call(http.MethodDelete, "/api/routes?prefix=/a", ""); w.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204", w.Code)
	}
	if len(ta.pub.routes) != 1 || len(ta.pub.routes[0]) != 0 {
		t.Fatalf("published %v, want one empty snapshot", ta.pub.routes)
	}
}

func TestPurge(t *testing.T) {
	ta := newAdmin()
	ctx := context.Background()
	later := time.Now().Add(time.Minute)
	for _, k := range []string{"/img/a.png", "/img/b.png", "/css/site.css"} {
		_ = ta.cache.Set(ctx, k, storage.Entry{Status: 200, Body: []byte("x"), Expires: later})
	}

	w := ta.call(http.MethodPost, "/api/cache/purge?prefix=/img", "")
	var got struct {
		Purged int `json:"purged"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil {
		t.Fatalf("status %d, body %s", w.Code, w.Body)
	}
	if got.Purged != 2 || ta.cache.Len() != 1 {
		t.Fatalf("purged %d, %d left; want 2 purged, 1 left", got.Purged, ta.cache.Len())
	}
	if len(ta.pub.purges) != 1 || ta.pub.purges[0] != "/img" {
		t.Fatalf("edges were told %v, want [/img]", ta.pub.purges)
	}

	if w := ta.call(http.MethodPost, "/api/cache/purge?prefix=img", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("prefix without slash: status %d, want 400", w.Code)
	}
}

func TestListEdges(t *testing.T) {
	ta := newAdmin()
	ta.pub.edges = []storage.Edge{{URL: "http://localhost:8080", Prefixes: []string{"/"}}}

	w := ta.call(http.MethodGet, "/api/edges", "")
	var got []storage.Edge
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", w.Code, w.Body)
	}
	if len(got) != 1 || got[0].URL != "http://localhost:8080" || got[0].Prefixes[0] != "/" {
		t.Fatalf("edges = %+v", got)
	}
}

func TestServesUI(t *testing.T) {
	w := newAdmin().call(http.MethodGet, "/", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("status %d: want the UI page", w.Code)
	}
}

// Acceptance test for ex-7. Delete the t.Skip line when you start it.
func TestToken(t *testing.T) {
	t.Skip("TODO(ex-7): check Admin.Token")

	ta := newAdmin()
	ta.Token = "s3cret"

	if w := ta.call(http.MethodGet, "/api/routes", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status %d, want 401", w.Code)
	}
	if w := ta.call(http.MethodGet, "/api/routes", "", "Authorization", "Bearer wrong"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: status %d, want 401", w.Code)
	}
	if w := ta.call(http.MethodGet, "/api/routes", "", "Authorization", "Bearer s3cret"); w.Code != http.StatusOK {
		t.Fatalf("right token: status %d, want 200", w.Code)
	}
	if w := ta.call(http.MethodGet, "/", ""); w.Code != http.StatusOK {
		t.Fatalf("the UI page itself must stay open: status %d", w.Code)
	}
}
