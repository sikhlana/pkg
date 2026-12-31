package httpaccesslog

import (
	"context"
	"slices"
	"sync"

	"go.saifmahmud.name/pkg/http/httpserver/requestinfo"
)

// shownKey keys a request's shown in its context.
type shownKey struct{}

// shown is the names a request's handlers list as safe to show, all on one route. It's behind a mutex, since a handler
// that outlived a timeout can list more while the line is written.
type shown struct {
	mu    sync.Mutex
	at    place
	names []string
}

// place is where names were listed: the route reported by then, if any. An inner router's :id isn't an outer one's.
type place struct {
	route  requestinfo.Route
	routed bool
}

// is reports whether p and other are one route with the same path values. A router inside another can use the same
// template, and only equal values make its :id the one the outer route listed.
func (p place) is(other place) bool {
	return p.routed == other.routed && p.route.Template == other.route.Template &&
		slices.Equal(p.route.Values, other.route.Values)
}

// Show lists names as safe to show for the request ctx belongs to, beside the names [Settings.Show] lists for its
// server: its line logs their values, path values and query values alike, as they are. Names match exactly, calls add
// up, and an empty name is left out. It does nothing on a server without an access log, or with one whose level the
// logger doesn't handle.
//
// Names belong to the route the request has matched when they're listed, and to its path values. Once another is
// reported, by a router inside the first or because the names were listed before routing, they no longer count, even
// when the two share a template. A handler that reports no route, such as http.ServeMux's, lists its names for the
// request itself.
//
// List names in a route's middleware, ahead of a guard, so they also count for the requests the guard refuses; the
// route subpackage's Show is that middleware for Echo.
func Show(ctx context.Context, names ...string) {
	s, ok := ctx.Value(shownKey{}).(*shown)

	if !ok {
		return
	}

	var at place

	if info, recorded := requestinfo.FromContext(ctx); recorded {
		at.route, at.routed = info.Route()
	}

	s.add(at, names)
}

// add lists names at the place given, dropping those listed at another. It copies them, so a slice its caller uses for
// other requests never holds this one's.
func (s *shown) add(at place, names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.at.is(at) {
		s.at, s.names = at, nil
	}

	for _, name := range names {
		if name != "" {
			s.names = append(s.names, name)
		}
	}
}

// listed returns a copy of the names listed at the place given.
func (s *shown) listed(at place) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.at.is(at) {
		return nil
	}

	return slices.Clone(s.names)
}
