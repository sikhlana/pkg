package grpcserver

import (
	"cmp"
	"fmt"
	"slices"

	"connectrpc.com/connect/v2"
	"go.uber.org/fx"
)

// Interceptor wraps every call a server serves, before any message is decoded: Intercept returns the function that
// serves a call, around next. It runs once, when the server is built, so per-call state belongs in the function it
// returns, which must pass next a context derived from the one it's given.
type Interceptor interface {
	Intercept(next connect.ServerFunc) connect.ServerFunc
}

// InterceptorFunc adapts a function to an [Interceptor]. A [connect.ServerInterceptor] converts to it.
type InterceptorFunc func(next connect.ServerFunc) connect.ServerFunc

// Intercept calls f.
func (f InterceptorFunc) Intercept(next connect.ServerFunc) connect.ServerFunc {
	return f(next)
}

// OrderedInterceptor is an [Interceptor] that declares where it runs. Lower orders run first, outermost; an
// Interceptor that isn't an OrderedInterceptor counts as order 0. Interceptors with equal orders keep their given
// order within a slice, and run in an unspecified relative order across a server's group.
type OrderedInterceptor interface {
	Interceptor
	Order() int
}

// ordered is the OrderedInterceptor Ordered returns.
type ordered struct {
	Interceptor

	order int
}

// Order returns the order Ordered was given.
func (o ordered) Order() int {
	return o.order
}

// Ordered returns i at order, replacing any order i declares itself, so an app can place an interceptor it didn't
// write. Given its own result, it replaces the order rather than wrapping it again.
func Ordered(order int, i Interceptor) OrderedInterceptor {
	if o, ok := i.(ordered); ok {
		i = o.Interceptor
	}

	return ordered{Interceptor: i, order: order}
}

// chain returns interceptors as connect takes them, lowest order first, keeping their given order for ties, without
// the absent ones.
func chain(interceptors []Interceptor) []connect.ServerInterceptor {
	sorted := slices.DeleteFunc(slices.Clone(interceptors), absent)

	slices.SortStableFunc(sorted, func(a, b Interceptor) int {
		return cmp.Compare(orderOf(a), orderOf(b))
	})

	chained := make([]connect.ServerInterceptor, len(sorted))

	for n, i := range sorted {
		chained[n] = i.Intercept
	}

	return chained
}

// absent reports whether i stands for no interceptor: nil, a nil pointer, func, map, slice or channel behind the
// interface, or one of those wrapped by Ordered.
func absent(i Interceptor) bool {
	if o, ok := i.(ordered); ok {
		return absent(o.Interceptor)
	}

	return isNil(i)
}

// orderOf returns i's declared order, or 0 when it declares none.
func orderOf(i Interceptor) int {
	if o, ok := i.(OrderedInterceptor); ok {
		return o.Order()
	}

	return 0
}

// InterceptorGroup returns the fx group tag the server name collects its interceptors from,
// group:"grpcserver:interceptor:NAME", for injecting a server's interceptors elsewhere. Add to it with
// [ProvideInterceptor]: a constructor registered into the group directly isn't checked against the provided servers,
// so a misspelled name is silently never served.
func InterceptorGroup(name string) string {
	return fmt.Sprintf(`group:"grpcserver:interceptor:%s"`, name)
}

// ProvideInterceptor adds the interceptor constructor builds to the server name's, run as [OrderedInterceptor]
// describes. constructor can take any parameters fx can supply, and returns any type that implements [Interceptor],
// optionally followed by an error. It's called only when the server is built. Naming a server no [ProvideServer]
// provides fails startup with [ErrUnknownServer], and an invalid name with [ErrInvalidName]. A constructor that
// returns a nil Interceptor leaves it out, for a condition known only when the server is built. anns are applied after
// its own; one that tags or converts the result fails startup.
func ProvideInterceptor(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Options(
		fx.Provide(fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Interceptor)), fx.ResultTags(InterceptorGroup(name))}, anns...)...,
		)),
		fx.Supply(fx.Annotate(name, fx.ResultTags(interceptorTargets))),
	)
}
