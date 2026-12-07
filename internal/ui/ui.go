// Package ui is the control plane UI: one static HTML page that calls
// the admin JSON API from the browser. It holds no logic of its own;
// anything it can do, curl can do too.
package ui

import (
	_ "embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

// The page is compiled into the binary, so there is one file to deploy.
//
//go:embed index.html
var page []byte

// Mount serves the page at GET /.
func Mount(r gin.IRoutes) {
	r.GET("/", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", page)
	})
}
