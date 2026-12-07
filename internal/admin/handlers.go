package admin

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"golang-proxy/internal/storage"
)

// listRoutes: GET /api/routes
func (a *Admin) listRoutes(c *gin.Context) {
	routes, err := a.routes.List(c.Request.Context())
	if err != nil {
		a.fail(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, routes)
}

// saveRoute: POST /api/routes {"prefix":"/","upstream":"http://...","cache_ttl":30}
func (a *Admin) saveRoute(c *gin.Context) {
	var in storage.Route
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body must be JSON: " + err.Error()})
		return
	}
	rt, err := cleanRoute(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := a.routes.Save(c.Request.Context(), rt); err != nil {
		a.fail(c, http.StatusInternalServerError, err)
		return
	}
	if err := a.Publish(c.Request.Context()); err != nil {
		a.fail(c, http.StatusInternalServerError, errors.New("saved, but edges were not told: "+err.Error()))
		return
	}
	c.JSON(http.StatusCreated, rt)
}

// deleteRoute: DELETE /api/routes?prefix=/api
func (a *Admin) deleteRoute(c *gin.Context) {
	err := a.routes.Delete(c.Request.Context(), c.Query("prefix"))
	if errors.Is(err, storage.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "no route with that prefix"})
		return
	}
	if err != nil {
		a.fail(c, http.StatusInternalServerError, err)
		return
	}
	if err := a.Publish(c.Request.Context()); err != nil {
		a.fail(c, http.StatusInternalServerError, errors.New("deleted, but edges were not told: "+err.Error()))
		return
	}
	c.Status(http.StatusNoContent)
}

// listCache: GET /api/cache. Shows L2 only: each edge's L1 lives in that
// edge's memory, which the admin cannot see.
func (a *Admin) listCache(c *gin.Context) {
	items, err := a.cache.List(c.Request.Context())
	if err != nil {
		a.fail(c, http.StatusServiceUnavailable, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// purge: POST /api/cache/purge?prefix=/img. Clears L2 here, then tells
// every edge to clear its L1.
func (a *Admin) purge(c *gin.Context) {
	prefix := c.DefaultQuery("prefix", "/")
	if !strings.HasPrefix(prefix, "/") {
		c.JSON(http.StatusBadRequest, gin.H{"error": `prefix must start with "/"`})
		return
	}
	n, err := a.cache.Purge(c.Request.Context(), prefix)
	if err != nil {
		a.fail(c, http.StatusServiceUnavailable, err)
		return
	}
	if err := a.bus.PublishPurge(c.Request.Context(), prefix); err != nil {
		a.fail(c, http.StatusServiceUnavailable, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"purged": n})
}

// listEdges: GET /api/edges. The edges that sent a heartbeat lately,
// with the routes each one has loaded. Read from Redis, not from the edges.
func (a *Admin) listEdges(c *gin.Context) {
	edges, err := a.bus.Edges(c.Request.Context())
	if err != nil {
		a.fail(c, http.StatusServiceUnavailable, err)
		return
	}
	c.JSON(http.StatusOK, edges)
}

// fail logs the real error and sends it to the caller. This API is for
// operators, so showing the error helps more than it leaks.
func (a *Admin) fail(c *gin.Context, status int, err error) {
	a.log.Error("admin request failed", "path", c.FullPath(), "err", err)
	c.JSON(status, gin.H{"error": err.Error()})
}
