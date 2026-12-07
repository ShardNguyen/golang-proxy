package memory

import (
	"context"
	"sort"
	"sync"

	"golang-proxy/internal/storage"
)

// RouteRepository is an in-process storage.RouteRepository for tests.
type RouteRepository struct {
	mu     sync.Mutex
	routes map[string]storage.Route
}

// NewRouteRepository returns an empty repository.
func NewRouteRepository() *RouteRepository {
	return &RouteRepository{routes: make(map[string]storage.Route)}
}

// List implements storage.RouteRepository. Routes are sorted by prefix.
func (r *RouteRepository) List(_ context.Context) ([]storage.Route, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]storage.Route, 0, len(r.routes))
	for _, rt := range r.routes {
		out = append(out, rt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Prefix < out[j].Prefix })
	return out, nil
}

// Save implements storage.RouteRepository.
func (r *RouteRepository) Save(_ context.Context, rt storage.Route) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.routes[rt.Prefix] = rt
	return nil
}

// Delete implements storage.RouteRepository.
func (r *RouteRepository) Delete(_ context.Context, prefix string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.routes[prefix]; !ok {
		return storage.ErrNotFound
	}
	delete(r.routes, prefix)
	return nil
}
