package postgres

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"golang-proxy/internal/storage"
)

// This test needs a real database:
//
//	docker compose up -d postgres
//	DATABASE_URL=postgres://proxy:proxy@localhost:5432/proxy go test ./internal/storage/postgres
func TestRouteRepository(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repo := NewRouteRepository(db)
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const prefix = "/__test__"
	t.Cleanup(func() { _ = repo.Delete(ctx, prefix) })

	if err := repo.Save(ctx, storage.Route{Prefix: prefix, Upstream: "http://a", CacheTTL: 5}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, storage.Route{Prefix: prefix, Upstream: "http://b", CacheTTL: 9}); err != nil {
		t.Fatal(err)
	}

	routes, err := repo.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, rt := range routes {
		if rt.Prefix == prefix {
			found++
			if rt.Upstream != "http://b" || rt.CacheTTL != 9 {
				t.Fatalf("second Save must update the row, got %+v", rt)
			}
		}
	}
	if found != 1 {
		t.Fatalf("found %d rows for %s, want 1", found, prefix)
	}

	if err := repo.Delete(ctx, prefix); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, prefix); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("second Delete = %v, want ErrNotFound", err)
	}
}
