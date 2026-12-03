package httpclient

import (
	"cmp"
	"fmt"
	"net/http"
	"reflect"
	"slices"

	"go.uber.org/fx"
)

// Middleware handles a request on its way to the transport. It calls next to pass the request on, or returns a
// response itself to end it there. next is the rest of the chain after this middleware, built once when the chain is,
// so it's the same for every request and safe for concurrent use.
type Middleware interface {
	RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error)
}

// OrderedMiddleware is a Middleware that declares where it runs in a chain. Lower orders run first, outermost; a
// Middleware that isn't an OrderedMiddleware counts as order 0. Middleware with equal orders run in an unspecified
// relative order.
type OrderedMiddleware interface {
	Middleware
	Order() int
}

// MiddlewareFunc adapts a function to a Middleware.
type MiddlewareFunc func(r *http.Request, next http.RoundTripper) (*http.Response, error)

// RoundTrip calls f.
func (f MiddlewareFunc) RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error) {
	return f(r, next)
}

// Decorator adapts a function that wraps a round tripper, as most of the ecosystem's client middleware is written, to
// a Middleware. Chain calls it once, with its position's next, and puts what it returns in the chain, so its setup
// runs when the chain is built rather than per request. A constructor of another shape, such as otelhttp.NewTransport,
// becomes one through a closure:
//
//	httpclient.Decorator(func(next http.RoundTripper) http.RoundTripper {
//		return otelhttp.NewTransport(next, otelhttp.WithTracerProvider(tp))
//	})
type Decorator func(next http.RoundTripper) http.RoundTripper

// RoundTrip wraps next and sends the request through the result. It calls the function on every request, so it's
// correct but slow; Chain never calls it.
func (d Decorator) RoundTrip(r *http.Request, next http.RoundTripper) (*http.Response, error) {
	return d(next).RoundTrip(r)
}

// ordered is the OrderedMiddleware Ordered returns.
type ordered struct {
	Middleware

	order int
}

// Order returns the order Ordered was given.
func (o ordered) Order() int {
	return o.order
}

// Ordered returns m at order, replacing any order m declares itself, so an app can place middleware it didn't write.
func Ordered(order int, m Middleware) OrderedMiddleware {
	if o, ok := m.(ordered); ok {
		m = o.Middleware
	}

	return ordered{Middleware: m, order: order}
}

// Chain returns rt wrapped in mws, lowest order outermost, with rt innermost. Middleware with equal orders keep their
// relative order in mws. A Decorator, bare or wrapped by Ordered, is called once with the rest of the chain after it.
// A nil Middleware, a nil pointer, func, map, slice or channel behind one, or either wrapped by Ordered, is left out,
// so a constructor can return nil to leave its middleware out. Chain with no middleware left returns rt itself.
func Chain(rt http.RoundTripper, mws ...Middleware) http.RoundTripper {
	sorted := slices.DeleteFunc(slices.Clone(mws), absent)

	slices.SortStableFunc(sorted, func(a, b Middleware) int {
		return cmp.Compare(orderOf(a), orderOf(b))
	})

	for _, m := range slices.Backward(sorted) {
		if d, ok := unwrap(m).(Decorator); ok {
			rt = d(rt)

			continue
		}

		rt = &link{middleware: m, next: rt}
	}

	return rt
}

// link is one position in a chain: a middleware and the rest of the chain after it.
type link struct {
	middleware Middleware
	next       http.RoundTripper
}

// RoundTrip passes the request to the middleware, with the rest of the chain as its next.
func (l *link) RoundTrip(r *http.Request) (*http.Response, error) {
	return l.middleware.RoundTrip(r, l.next)
}

// CloseIdleConnections closes the idle connections of the rest of the chain, when it can, so http.Client's
// CloseIdleConnections still reaches the transport through middleware.
func (l *link) CloseIdleConnections() {
	if c, ok := l.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// unwrap returns the Middleware Ordered was given, or m itself.
func unwrap(m Middleware) Middleware {
	if o, ok := m.(ordered); ok {
		return o.Middleware
	}

	return m
}

// absent reports whether m stands for no middleware: nil, a nil pointer, func, map, slice or channel behind the
// interface, or one of those wrapped by Ordered. A nil pointer whose methods would have worked is left out too, since
// returning one almost always means none.
func absent(m Middleware) bool {
	return isNil(unwrap(m))
}

// isNil reports whether v is nil, or a nil pointer, func, map, slice or channel behind an interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}

// orderOf returns m's declared order, or 0 when it declares none.
func orderOf(m Middleware) int {
	if o, ok := m.(OrderedMiddleware); ok {
		return o.Order()
	}

	return 0
}

// MiddlewareGroup returns the fx group tag the client name collects its middleware from, for injecting a client's
// middleware elsewhere. Add to it with ProvideMiddleware: a constructor registered into the group directly isn't
// checked against the provided clients, so a misspelled name is silently never used.
func MiddlewareGroup(name string) string {
	return fmt.Sprintf(`group:"httpclient:middleware:%s"`, name)
}

// ProvideMiddleware adds the middleware constructor builds to the client name's chain. constructor can take any
// parameters fx can supply, and returns any type that implements Middleware, optionally followed by an error. It's
// called only when the client is built. Naming a client no ProvideClient provides fails startup with
// ErrUnknownClient, and an invalid name with ErrInvalidName. A constructor that returns a nil Middleware, as Chain
// describes it, leaves its middleware out. anns are applied after its own; one that tags or converts the result fails
// startup.
func ProvideMiddleware(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Options(
		fx.Provide(fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Middleware)), fx.ResultTags(MiddlewareGroup(name))}, anns...)...,
		)),
		fx.Supply(fx.Annotate(name, fx.ResultTags(middlewareTargets))),
	)
}
