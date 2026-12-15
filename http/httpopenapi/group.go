package httpopenapi

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/labstack/echo/v5"
)

// Group registers routes on the Echo group it wraps, as that group would, and records each one's description in its
// Document. Make one with Document.On inside a handler's Register. A route that can't be described panics, naming it,
// which httprouter's Provider recovers into ErrRouteRegistration, so a bad route fails startup.
type Group struct {
	doc    *Document
	group  *echo.Group
	tags   []string
	guards []Guard
}

// GET registers and records a GET route.
func (g *Group) GET(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodGet, path, h, opts...)
}

// PUT registers and records a PUT route.
func (g *Group) PUT(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodPut, path, h, opts...)
}

// POST registers and records a POST route.
func (g *Group) POST(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodPost, path, h, opts...)
}

// DELETE registers and records a DELETE route.
func (g *Group) DELETE(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodDelete, path, h, opts...)
}

// OPTIONS registers and records an OPTIONS route.
func (g *Group) OPTIONS(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodOptions, path, h, opts...)
}

// HEAD registers and records a HEAD route.
func (g *Group) HEAD(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodHead, path, h, opts...)
}

// PATCH registers and records a PATCH route.
func (g *Group) PATCH(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodPatch, path, h, opts...)
}

// TRACE registers and records a TRACE route.
func (g *Group) TRACE(path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	return g.Add(http.MethodTrace, path, h, opts...)
}

// Add registers and records a route for method. It panics with ErrUnrepresentableRoute for a method OpenAPI has no
// field for, or a path with a match-any "*", and with the failure for a route whose types can't be described, such as
// ErrUndescribableType or ErrNotPluggedIn. A nil option is skipped.
func (g *Group) Add(method, path string, h echo.HandlerFunc, opts ...RouteOption) echo.RouteInfo {
	if !representable(method, path) {
		panic(fmt.Errorf("httpopenapi: Group.Add: %w: %s %s", ErrUnrepresentableRoute, method, path))
	}

	r := route{tags: slices.Clone(g.tags), guards: slices.Clone(g.guards)}

	for _, o := range opts {
		if o != nil {
			o.applyRoute(&r)
		}
	}

	info := g.group.Add(method, path, h, r.middleware...)

	if err := g.doc.record(info, r); err != nil {
		panic(fmt.Errorf("httpopenapi: Group.Add: recording %s %s: %w", info.Method, info.Path, err))
	}

	return info
}

// Use adds middleware to the routes the group registers afterwards, as echo.Group.Use does. It runs after the guards
// given to Document.On.
func (g *Group) Use(m ...echo.MiddlewareFunc) {
	g.group.Use(m...)
}

// Group returns a recording group nested under prefix with m, as echo.Group.Group does. It records into the same
// Document and starts with this group's tags and guards.
func (g *Group) Group(prefix string, m ...echo.MiddlewareFunc) *Group {
	return &Group{
		doc:    g.doc,
		group:  g.group.Group(prefix, m...),
		tags:   slices.Clone(g.tags),
		guards: slices.Clone(g.guards),
	}
}

// representable reports whether OpenAPI can describe a route for method at path: OpenAPI 3.1 path items have fields
// for eight methods only, and can't template a match-any "*".
func representable(method, path string) bool {
	switch method {
	case http.MethodGet, http.MethodPut, http.MethodPost, http.MethodDelete,
		http.MethodOptions, http.MethodHead, http.MethodPatch, http.MethodTrace:
		return !strings.Contains(path, "*")
	default:
		return false
	}
}
