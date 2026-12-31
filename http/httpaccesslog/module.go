package httpaccesslog

import (
	"fmt"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// wiring wires the access logs of httpserver's named servers.
var wiring = fxwiring.For("httpaccesslog")

// Module provides the [Provider], over the app's *slog.Logger when it has one. List it beside httpserver.Module.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)

// ProvideMiddleware logs the requests of httpserver's server name, through an access log built by the [Provider] with
// [WithName](name) from the [Spec] constructor returns. No other server's requests are logged.
//
// constructor can take any parameters fx can supply, and returns a Spec, optionally followed by an error; one returning
// anything else, such as the [Config], fails startup in every command with [ErrInvalidBuild]. So do an invalid name, with
// [ErrInvalidName], a name no ProvideServer provides, with httpserver.ErrUnknownServer, and adding it to one server
// twice. An invalid Spec fails startup in the commands that build the server. anns are applied to constructor after
// its own, for its inputs and hooks; one that tags or converts the result fails startup.
func ProvideMiddleware(name string, constructor any, anns ...fx.Annotation) fx.Option {
	// Checked here as well as by Instance, so an invalid name fails once, before httpserver checks it too.
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	built := wiring.NameTag("middleware::built", name)

	return fx.Options(
		wiring.Instance(
			name,
			constructor,
			newMiddleware,
			fxwiring.SpecAnnotations(anns...),
			fxwiring.ResultTags(built),
		),
		// Through httpserver's helper, which checks the server exists.
		httpserver.ProvideMiddleware(name, func(m *Middleware) *Middleware { return m }, fx.ParamTags(built)),
	)
}

// middlewareParams is the input of newMiddleware beside the server's name and its spec.
type middlewareParams struct {
	fx.In

	Provider Provider
}

// newMiddleware returns the access log of the server name.
func newMiddleware(name string, spec Spec, p middlewareParams) (*Middleware, error) {
	m, err := p.Provider(spec, WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building access log %q: %w", name, err)
	}

	return m, nil
}
