package httpopenapi

import (
	"encoding/json"

	"github.com/labstack/echo/v5"
)

// Guard is an authentication guard Guarded takes: its Echo middleware, the security schemes it accepts and whether it
// lets a request without credentials through. A Guard checks the bearer credential a request sends in its
// Authorization header, so every guard on a route checks that one credential: that's why a route documents only the
// schemes all its guards share, and why a route whose guards share none, one of them required, fails with
// ErrUnreachableRoute. A guard reading another header, such as X-Api-Key, doesn't fit. httpauth's Guard has these
// methods, so Guarded takes it, and neither module imports the other.
type Guard interface {
	// Middleware returns the guard's Echo middleware.
	Middleware() echo.MiddlewareFunc

	// SecuritySchemes returns the OpenAPI Security Scheme Objects the guard accepts, as JSON, by component name.
	SecuritySchemes() map[string]json.RawMessage

	// Optional reports whether the guard lets a request without credentials through.
	Optional() bool
}

// GuardedOption is the option Guarded returns: both a RouteOption and a GroupOption.
type GuardedOption struct {
	guard Guard
}

// Guarded runs g's middleware on a route and documents the route's security, so one declaration both guards and
// documents it. Given to a route, the middleware runs where the option stands among the route's Middleware options,
// after any guards of its group. Given to Document.On, it runs on every route the recording group, and any group nested
// in it, records, before the middleware those groups add with Use or Group and before the routes' own, so a nested
// group's middleware finds what the guard put on the context. Echo group middleware added before On runs before it;
// added after On, it doesn't reach the recorded routes. Routes registered on the Echo group directly aren't guarded.
// Several guards on one route or group run in the order given.
//
// Every guard on a route checks the one credential a request sends, so the operation's security lists one
// requirement for each scheme every guard reports, sorted by name, then the empty requirement when every guard is
// optional, and the route documents a 401 problem unless it describes its own. A route whose guards share no scheme,
// with one required, fails the router's build with ErrUnreachableRoute; a malformed scheme with
// ErrInvalidSecurityScheme; and two definitions of one scheme name with ErrSecuritySchemeClash. A nil guard leaves the
// option out.
func Guarded(g Guard) GuardedOption {
	return GuardedOption{guard: g}
}

func (o GuardedOption) applyRoute(r *route) {
	if isNil(o.guard) {
		return
	}

	r.middleware = append(r.middleware, o.guard.Middleware())
	r.guards = append(r.guards, o.guard)
}

func (o GuardedOption) applyGroup(g *Group) {
	if isNil(o.guard) {
		return
	}

	g.group = g.group.Group("", o.guard.Middleware())
	g.guards = append(g.guards, o.guard)
}
