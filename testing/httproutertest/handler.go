package httproutertest

import (
	"slices"
	"testing"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httprouter"
)

// handlerServer names the server NewHandler declares.
const handlerServer = "httproutertest"

// NewHandler serves the Handler handler builds on a server of its own, named httproutertest, with a zero
// httprouter.Config and no server middleware, wrapped, when the app has a tracer provider, meter provider or
// propagator, in the server's telemetry, so a handler can be tested without its package's module. opts are as for New:
// httpserver.Module, httprouter.Module, the app's plug-in modules and fakes for handler's dependencies. A server of the
// same name among opts fails startup with fx's error that the server's name tag is already provided. As for New, opts
// must be options fx accepts in a module, so not fx.StartTimeout, fx.StopTimeout, fx.RecoverFromPanics or fx.Logger and
// fx.WithLogger.
func NewHandler(t testing.TB, handler any, opts ...fx.Option) *Env {
	t.Helper()

	return New(t, handlerServer, append(slices.Clone(opts),
		httprouter.ProvideServer(handlerServer, func() httprouter.Config { return httprouter.Config{} }, handler),
	)...)
}
