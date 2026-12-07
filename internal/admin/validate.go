package admin

import (
	"errors"
	"net/url"
	"strings"

	"golang-proxy/internal/storage"
)

// cleanRoute checks a route typed by a human and puts it in the one form
// the rest of the code expects. Bad input stops here, at the edge of the
// system, so edge never has to guess.
func cleanRoute(in storage.Route) (storage.Route, error) {
	prefix := strings.TrimSpace(in.Prefix)
	if !strings.HasPrefix(prefix, "/") {
		return storage.Route{}, errors.New(`prefix must start with "/"`)
	}
	// "/api/" and "/api" mean the same thing; keep one spelling.
	if prefix = strings.TrimRight(prefix, "/"); prefix == "" {
		prefix = "/"
	}

	upstream := strings.TrimRight(strings.TrimSpace(in.Upstream), "/")
	u, err := url.Parse(upstream)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return storage.Route{}, errors.New("upstream must look like http://host:port")
	}

	if in.CacheTTL < 0 {
		return storage.Route{}, errors.New("cache_ttl must be 0 (off) or more seconds")
	}

	return storage.Route{Prefix: prefix, Upstream: upstream, CacheTTL: in.CacheTTL}, nil
}
