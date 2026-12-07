// Package admin is the control plane API: where operators change routes
// and purge the cache.
//
// A change goes through three places, in this order:
//
//  1. Postgres (storage.RouteRepository): the source of truth.
//  2. Redis snapshot + pub/sub (Publisher): how edges hear about it.
//  3. Each edge's memory: updated by edge.Sync, not by this package.
//
// The admin never calls an edge directly, so it does not need to know
// how many edges exist or where they run.
package admin

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"golang-proxy/internal/storage"
	"golang-proxy/internal/ui"
)

// Publisher tells the edges about changes. *bus.Bus is one.
type Publisher interface {
	PublishRoutes(ctx context.Context, routes []storage.Route) error
	PublishPurge(ctx context.Context, prefix string) error
}

// Admin serves the control plane API and UI. Create it with New.
type Admin struct {
	// Token, when set, must be sent as "Authorization: Bearer <Token>"
	// on every /api call.
	//
	// TODO(ex-7): it is not checked yet, so anyone who can reach this
	// port can point your domain at their own server.
	Token string

	routes storage.RouteRepository
	cache  storage.Cache // the shared L2 cache; edges purge their own L1
	pub    Publisher
	log    *slog.Logger
}

// New returns an admin over the given storage.
func New(routes storage.RouteRepository, cache storage.Cache, pub Publisher) *Admin {
	return &Admin{routes: routes, cache: cache, pub: pub, log: slog.Default()}
}

// Handler returns the HTTP handler: the UI at / and the JSON API at /api.
func (a *Admin) Handler() http.Handler {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	ui.Mount(r)

	api := r.Group("/api")
	api.GET("/routes", a.listRoutes)
	api.POST("/routes", a.saveRoute)
	api.DELETE("/routes", a.deleteRoute) // ?prefix=/api
	api.GET("/cache", a.listCache)
	api.POST("/cache/purge", a.purge) // ?prefix=/img, default "/"
	return r
}

// Publish sends the full route list from Postgres to the edges.
func (a *Admin) Publish(ctx context.Context) error {
	routes, err := a.routes.List(ctx)
	if err != nil {
		return err
	}
	return a.pub.PublishRoutes(ctx, routes)
}

// Republish calls Publish every `every` until ctx is done. It repairs
// the snapshot if Redis restarted empty or a publish failed earlier.
func (a *Admin) Republish(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.Publish(ctx); err != nil {
				a.log.Warn("republish failed", "err", err)
			}
		}
	}
}
