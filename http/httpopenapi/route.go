package httpopenapi

import (
	"reflect"
	"slices"

	"github.com/labstack/echo/v5"
)

// RouteOption describes a route a Group records, or adds to how it's registered.
type RouteOption interface {
	applyRoute(r *route)
}

// GroupOption sets a default for every route a Group records.
type GroupOption interface {
	applyGroup(g *Group)
}

// route is what a route's options describe.
type route struct {
	accepts     reflect.Type
	responses   []response
	summary     string
	description string
	operationID string
	tags        []string
	middleware  []echo.MiddlewareFunc
	guards      []Guard
}

// response is one status a route responds with: a body of type t, or no body when t is nil.
type response struct {
	status int
	t      reflect.Type
}

// routeOption adapts a function to a RouteOption.
type routeOption func(r *route)

func (f routeOption) applyRoute(r *route) {
	f(r)
}

// Accepts describes the route's request as a T: a struct's binding fields become parameters and its other fields
// the request body, and any other type is the body. An operation accepting a type also documents the 422 validation
// problem, unless the route describes its own 422. Given more than once, the last wins.
func Accepts[T any]() RouteOption {
	return routeOption(func(r *route) {
		r.accepts = reflect.TypeFor[T]()
	})
}

// Responds describes a response with status and a body of type T. A route may respond with any number of statuses;
// a status given twice keeps the last.
func Responds[T any](status int) RouteOption {
	return routeOption(func(r *route) {
		r.responses = append(r.responses, response{status: status, t: reflect.TypeFor[T]()})
	})
}

// RespondsEmpty describes a response with status and no body, such as a 204.
func RespondsEmpty(status int) RouteOption {
	return routeOption(func(r *route) {
		r.responses = append(r.responses, response{status: status})
	})
}

// Summary sets the operation's summary.
func Summary(s string) RouteOption {
	return routeOption(func(r *route) {
		r.summary = s
	})
}

// Description sets the operation's description, in CommonMark.
func Description(s string) RouteOption {
	return routeOption(func(r *route) {
		r.description = s
	})
}

// OperationID sets the operation's id. Without one, the id is derived from the method and path, unique within the
// document. Two routes given the same id fail the router's build with ErrDuplicateOperationID.
func OperationID(id string) RouteOption {
	return routeOption(func(r *route) {
		r.operationID = id
	})
}

// Middleware adds route middleware, as the middleware arguments of Echo's registration methods do.
func Middleware(m ...echo.MiddlewareFunc) RouteOption {
	return routeOption(func(r *route) {
		r.middleware = append(r.middleware, m...)
	})
}

// TagsOption is the option Tags returns: on a route it adds to the route's tags, and on a Group to the tags of every
// route the group records.
type TagsOption []string

func (t TagsOption) applyRoute(r *route) {
	r.tags = appendNew(r.tags, t)
}

func (t TagsOption) applyGroup(g *Group) {
	g.tags = appendNew(g.tags, t)
}

// appendNew appends to tags each of more it doesn't hold yet.
func appendNew(tags, more []string) []string {
	for _, tag := range more {
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}

	return tags
}

// Tags tags an operation, or, given to Document.On, every operation the group records, before the route's own. A tag
// given twice is listed once.
func Tags(tags ...string) TagsOption {
	return TagsOption(tags)
}
