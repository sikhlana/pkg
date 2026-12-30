// Package requestinfo carries what a request turned out to be, its matched route or its RPC, from the layer that finds
// out to middleware outside it. A middleware that wants to know, such as an access log, puts an Info on the request's
// context, a router or an RPC server inside it reports to that Info, and the middleware reads it once the request has
// been handled. An httpserver Server adds no Info itself, so a request nobody records costs a layer one context lookup.
package requestinfo

import (
	"context"
	"sync"
)

// contextKey keys an Info in a context.
type contextKey struct{}

// Route is the route a request matched.
type Route struct {
	// Template is the route as it was registered, such as /users/:id.
	Template string
	// Values are the request's path values, in the route's order.
	Values []Value
}

// Value is one path value of a request.
type Value struct {
	Name  string
	Value string
}

// RPC is the call a request made.
type RPC struct {
	// Procedure is the full name of the method called, without a leading slash, such as acme.v1.SitesService/Get.
	Procedure string
	// Code is the code the caller received, by its gRPC name, such as NOT_FOUND. It's empty until the call returns.
	Code string
	// Status is Code's HTTP equivalent, which can differ from the status sent: a failed gRPC call is an HTTP 200. It's
	// zero until the call returns.
	Status int
}

// Info is the record of one request that the layers inside a server report to. The zero Info holds nothing and is ready
// to use. It's safe for concurrent use, since a middleware that times out can read it while the handler still runs.
type Info struct {
	mu     sync.Mutex
	route  Route
	routed bool
	rpc    RPC
	called bool
}

// NewContext returns a copy of ctx carrying i, for the layers inside to report to. It hides an Info that ctx already
// carries, so a middleware uses the one [FromContext] finds, when there is one, rather than add its own.
func NewContext(ctx context.Context, i *Info) context.Context {
	return context.WithValue(ctx, contextKey{}, i)
}

// FromContext returns the Info ctx carries, and false when it carries none, which means nobody records the request.
func FromContext(ctx context.Context) (*Info, bool) {
	i, ok := ctx.Value(contextKey{}).(*Info)

	return i, ok
}

// SetRoute reports the route the request matched, replacing one reported earlier. i keeps route.Values rather than a
// copy, so the caller must not change them afterwards, as a router that reuses them for its next request would.
func (i *Info) SetRoute(route Route) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.route, i.routed = route, true
}

// Route returns the route last reported, and false when none was.
func (i *Info) Route() (Route, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()

	return i.route, i.routed
}

// SetRPC reports the call the request made, replacing one reported earlier. A server reports it as the call arrives,
// with the procedure alone, and again with the code and status once it returns.
func (i *Info) SetRPC(rpc RPC) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.rpc, i.called = rpc, true
}

// RPC returns the call last reported, and false when none was.
func (i *Info) RPC() (RPC, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()

	return i.rpc, i.called
}
