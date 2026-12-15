package httpauth

import "context"

// contextKey is the key a value of type T is kept under on a context, one key type per T, so values of different
// types never collide.
type contextKey[T any] struct{}

// NewContext returns a copy of ctx carrying v, where [FromContext] with the same T finds it. A [Guard] puts the value
// its authenticator returns there; call it in handler tests, or to authenticate outside Echo.
func NewContext[T any](ctx context.Context, v T) context.Context {
	return context.WithValue(ctx, contextKey[T]{}, v)
}

// FromContext returns the value of type T on ctx, reporting whether there is one. A route behind an optional guard
// that took no token, or a type no guard put there, reports none.
func FromContext[T any](ctx context.Context) (T, bool) {
	v, ok := ctx.Value(contextKey[T]{}).(T)

	return v, ok
}
