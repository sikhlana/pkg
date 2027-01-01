package httpclient

import (
	"fmt"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires httpclient's named clients.
var wiring = fxwiring.For("httpclient")

// clientNames and middlewareTargets carry the names ProvideClient and ProvideMiddleware were given, for Module's
// check. They're strings, so collecting them builds nothing.
const (
	clientNames       = `group:"httpclient:client_names"`
	middlewareTargets = `group:"httpclient:middleware_targets"`
)

// Module provides the Provider, over the app's *slog.Logger and *dialer.Dialers when it has them, and checks at startup
// that every name given to ProvideMiddleware matches a ProvideClient.
var Module = wiring.Module(
	fx.Provide(NewProvider),
	fx.Invoke(checkNames),
)

// namesParams is the input of Module's name check.
type namesParams struct {
	fx.In

	Clients []string `group:"httpclient:client_names"`
	Targets []string `group:"httpclient:middleware_targets"`
}

// checkNames fails with ErrUnknownClient for the first middleware target, in sorted order, that names no client.
func checkNames(p namesParams) error {
	for _, target := range slices.Compact(slices.Sorted(slices.Values(p.Targets))) {
		if !slices.Contains(p.Clients, target) {
			return fmt.Errorf("%w: %q", ErrUnknownClient, target)
		}
	}

	return nil
}
