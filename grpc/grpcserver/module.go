package grpcserver

import (
	"fmt"
	"reflect"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires grpcserver's named servers.
var wiring = fxwiring.For("grpcserver")

// serverNames and interceptorTargets carry the names ProvideServer and ProvideInterceptor were given, for Module's
// check. They're strings, so collecting them builds nothing.
const (
	serverNames        = `group:"grpcserver:server_names"`
	interceptorTargets = `group:"grpcserver:interceptor_targets"`
)

// Module provides the [Provider], over the app's *slog.Logger when it has one, and checks at startup that every name
// given to [ProvideInterceptor] matches a [ProvideServer]. List it beside [httpserver.Module].
var Module = wiring.Module(
	fx.Provide(NewProvider),
	fx.Invoke(checkNames),
)

// namesParams is the input of Module's name check.
type namesParams struct {
	fx.In

	Servers []string `group:"grpcserver:server_names"`
	Targets []string `group:"grpcserver:interceptor_targets"`
}

// checkNames fails with ErrUnknownServer for the first interceptor target, in sorted order, that names no server.
func checkNames(p namesParams) error {
	for _, target := range slices.Compact(slices.Sorted(slices.Values(p.Targets))) {
		if !slices.Contains(p.Servers, target) {
			return fmt.Errorf("%w: %q", ErrUnknownServer, target)
		}
	}

	return nil
}

// isNil reports whether v is nil, or a nil pointer, func, map, slice or channel behind an interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}
