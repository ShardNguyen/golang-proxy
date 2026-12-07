// admin runs the control plane: the JSON API and the UI on one port.
//
//	docker compose up -d   # Postgres + Redis
//	go run ./cmd/admin     # http://127.0.0.1:9090
//
// Settings come from the environment so the same binary runs anywhere:
//
//	DATABASE_URL  default postgres://proxy:proxy@localhost:5432/proxy
//	REDIS_ADDR    default localhost:6379
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"golang-proxy/internal/admin"
	"golang-proxy/internal/bus"
	"golang-proxy/internal/storage/postgres"
	"golang-proxy/internal/storage/rediscache"
)

func main() {
	// Loopback only: the control plane must never face the internet.
	addr := flag.String("addr", "127.0.0.1:9090", "listen address")
	flag.Parse()
	ctx := context.Background()

	db, err := pgxpool.New(ctx, env("DATABASE_URL", "postgres://proxy:proxy@localhost:5432/proxy"))
	if err != nil {
		log.Fatalf("postgres: %v", err)
	}
	defer db.Close()

	routes := postgres.NewRouteRepository(db)
	if err := routes.Migrate(ctx); err != nil {
		log.Fatalf("migrate: %v (is `docker compose up -d` running?)", err)
	}

	rdb := redis.NewClient(&redis.Options{Addr: env("REDIS_ADDR", "localhost:6379")})
	defer rdb.Close()

	a := admin.New(routes, rediscache.New(rdb), bus.New(rdb))
	a.Token = os.Getenv("ADMIN_TOKEN") // not enforced until ex-7

	// Push what Postgres has right away, so edges started before us get routes.
	if err := a.Publish(ctx); err != nil {
		log.Printf("first publish failed, will retry: %v", err)
	}
	go a.Republish(ctx, 30*time.Second)

	log.Printf("control plane on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, a.Handler()))
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
