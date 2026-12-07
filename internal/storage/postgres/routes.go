// Package postgres implements storage.RouteRepository on PostgreSQL.
//
// Only the admin process talks to Postgres. Edges never do: they get
// routes from Redis (see package bus), so a slow or dead database cannot
// take user traffic down with it.
package postgres

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"golang-proxy/internal/storage"
)

//go:embed schema.sql
var schema string

// RouteRepository is a storage.RouteRepository backed by Postgres.
type RouteRepository struct {
	db *pgxpool.Pool
}

// NewRouteRepository returns a repository that uses db.
func NewRouteRepository(db *pgxpool.Pool) *RouteRepository {
	return &RouteRepository{db: db}
}

// Migrate creates the tables if they do not exist yet.
func (r *RouteRepository) Migrate(ctx context.Context) error {
	if _, err := r.db.Exec(ctx, schema); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// List implements storage.RouteRepository.
func (r *RouteRepository) List(ctx context.Context) ([]storage.Route, error) {
	rows, err := r.db.Query(ctx, `SELECT prefix, upstream, cache_ttl FROM routes ORDER BY prefix`)
	if err != nil {
		return nil, fmt.Errorf("list routes: %w", err)
	}
	defer rows.Close()

	routes := []storage.Route{}
	for rows.Next() {
		var rt storage.Route
		if err := rows.Scan(&rt.Prefix, &rt.Upstream, &rt.CacheTTL); err != nil {
			return nil, fmt.Errorf("scan route: %w", err)
		}
		routes = append(routes, rt)
	}
	return routes, rows.Err()
}

// Save implements storage.RouteRepository. The values travel as $1..$3
// parameters, never glued into the SQL string, so input cannot change
// the query (no SQL injection).
func (r *RouteRepository) Save(ctx context.Context, rt storage.Route) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO routes (prefix, upstream, cache_ttl)
		VALUES ($1, $2, $3)
		ON CONFLICT (prefix) DO UPDATE
		SET upstream = EXCLUDED.upstream,
		    cache_ttl = EXCLUDED.cache_ttl,
		    updated_at = now()`,
		rt.Prefix, rt.Upstream, rt.CacheTTL)
	if err != nil {
		return fmt.Errorf("save route %q: %w", rt.Prefix, err)
	}
	return nil
}

// Delete implements storage.RouteRepository.
func (r *RouteRepository) Delete(ctx context.Context, prefix string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM routes WHERE prefix = $1`, prefix)
	if err != nil {
		return fmt.Errorf("delete route %q: %w", prefix, err)
	}
	if tag.RowsAffected() == 0 {
		return storage.ErrNotFound
	}
	return nil
}
