// Package clientip resolves a request's client IP behind trusted proxies. An httpserver Server puts its Resolver on the
// context every request starts with, so FromRequest works anywhere in the request: in middleware of any order, in a
// handler, and in an Echo router as its IPExtractor. Nothing is resolved until something asks.
package clientip

import (
	"context"
	"net/http"
)

// contextKey keys a Resolver in a context.
type contextKey struct{}

// NewContext returns a copy of ctx carrying r, for FromRequest to resolve with.
func NewContext(ctx context.Context, r Resolver) context.Context {
	return context.WithValue(ctx, contextKey{}, r)
}

// FromRequest returns r's client IP, resolved by the Resolver on r's context, or r's remote address without its port
// when the context carries none: a request no server served, or one whose context a handler replaced. Each call
// resolves again. Its type is assignable to Echo's IPExtractor.
func FromRequest(r *http.Request) string {
	resolver, _ := r.Context().Value(contextKey{}).(Resolver)

	return resolver.ClientIP(r)
}
