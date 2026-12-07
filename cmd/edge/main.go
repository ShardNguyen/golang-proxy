// edge runs the data plane: the reverse proxy that users hit.
//
//	go run ./cmd/edge                 # :8080
//	go run ./cmd/edge -addr :8081     # a second edge, same Redis
//
// An edge needs only Redis (REDIS_ADDR, default localhost:6379). It never
// opens the database: routes arrive from the control plane via internal/bus.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/bus"
	"golang-proxy/internal/edge"
	"golang-proxy/internal/storage/memory"
	"golang-proxy/internal/storage/rediscache"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()

	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr})
	defer rdb.Close()

	// L1 lives in this process; L2 is shared by every edge.
	e := edge.New(memory.NewCache(), rediscache.New(rdb))
	e.Timeout = 10 * time.Second // not enforced until ex-8

	ctx := context.Background()
	go e.Sync(ctx, bus.New(rdb), 30*time.Second)

	// TODO(ex-9): Ctrl+C kills in-flight requests mid-response. Catch
	// SIGINT/SIGTERM with signal.NotifyContext, then call srv.Shutdown
	// with a deadline so open requests can finish.
	srv := &http.Server{Addr: *addr, Handler: e.Handler()}
	log.Printf("edge on %s", *addr)
	log.Fatal(srv.ListenAndServe())
}
